import {test, expect} from "@playwright/test";
import {execFileSync} from "node:child_process";
import {randomUUID} from "node:crypto";

test.skip(process.env.ABA_LANGUAGE_RELIABILITY_E2E !== "1", "Requires the isolated local model and synthetic fixtures");

type Message = {role:string;content:string;data:{local?:boolean;handoff_notice?:boolean}};
test("real local FAQ inference through Playground and both mock transports", async ({page}) => {
  test.setTimeout(180000);
  const fixture = JSON.parse(execFileSync(process.env.ABA_BROWSER_FIXTURE_BIN!, ["demo",randomUUID()],{encoding:"utf8"}));
  const root = `/api/v1/organizations/${fixture.org}`;
  const foreign = JSON.parse(execFileSync(process.env.ABA_BROWSER_FIXTURE_BIN!, ["demo",randomUUID()],{encoding:"utf8"}));
  const question = "Когда работает тестовый офис?";
  const sharedQuery = "По каким дням вы принимаете посетителей?";
  const answer = "SYNTHETIC: тестовый офис открыт по будням с 09:00 до 17:00.";
  await page.goto("/login?method=password");
  await page.getByLabel("Email",{exact:true}).fill(fixture.owner.email);
  await page.getByLabel("Пароль",{exact:true}).fill(fixture.owner.password);
  await page.getByRole("button",{name:"Войти",exact:true}).click();
  await expect(page).toHaveURL(/\/dashboard$/);
  const csrf = (await page.context().cookies()).find(c=>c.name==="aba_csrf")!.value;
  const crossTenant = await page.request.get(`/api/v1/organizations/${foreign.org}/knowledge`);
  expect([403,404]).toContain(crossTenant.status());
  const post = async (path:string, data:unknown) => {
    const response = await page.request.post(root+path,{data,timeout:35000,
      headers:{"X-CSRF-Token":csrf,Origin:process.env.SMOKE_WEB_URL!}});
    expect(response.ok(),`${path}: ${response.status()} ${await response.text()}`).toBe(true);
    return response.json();
  };
  const draft = (await post("/knowledge",{action:"save",question,answer,category:"support"}))[0];
  await post("/knowledge",{action:"approve",id:draft.id,version:draft.version});
  const alternate = (await post("/knowledge",{action:"save",question:"Где находится офис?",answer:"SYNTHETIC: улица Тестовая, дом 1.",category:"support"}))[0];
  await post("/knowledge",{action:"approve",id:alternate.id,version:alternate.version});
  const agent = await (await page.request.get(root+"/agent/status")).json();
  expect(agent).toMatchObject({provider:"openai_compatible",model:"qwen3-1.7b-q8-0",local:true});

  await page.goto(`/dashboard/ai-playground?org=${fixture.org}`);
  await expect(page.getByText("Локальная LLM · тестовый контур")).toBeVisible();
  await page.getByRole("button",{name:"Новый тестовый диалог"}).click();
  await expect(page).toHaveURL(/[?&]chat=[0-9a-f-]{36}$/);
  await expect(page.getByText("Сообщений пока нет.",{exact:true})).toBeVisible();
  const chatID = new URL(page.url()).searchParams.get("chat");
  const chat = () => page.request.get(root+`/conversations/${chatID}`).then(r=>r.json());
  const send = async (text:string) => {
    await page.getByRole("textbox",{name:"Сообщение",exact:true}).fill(text);
    await page.getByRole("button",{name:"Отправить сообщение",exact:true}).click();
  };
  await send("Подскажите, когда у вас открыт офис?");
  await expect.poll(async()=> (await chat()).messages.at(-1)?.role,{timeout:26000}).toBe("assistant");
  const first = (await chat()).messages.at(-1);
  expect.soft(first).toMatchObject({role:"assistant",content:answer,data:{local:true}});
  console.log("playground FAQ",first?.content);
  await send("А во сколько закрывается?");
  await expect.poll(async()=> (await chat()).messages.filter((m:Message)=>m.role==="assistant").length,
    {timeout:28000}).toBe(2);
  const followup = (await chat()).messages.at(-1);
  expect.soft(followup).toMatchObject({role:"assistant",content:answer,data:{local:true}});
  console.log("playground follow-up",followup?.content);
  const messageRoute = `/conversations/${chatID}/messages`;
  const shared = await post(messageRoute,{text:sharedQuery,idempotency_key:randomUUID()});
  expect(shared.messages.at(-1)).toMatchObject({role:"assistant",content:answer,data:{local:true}});

  const number=String(parseInt(fixture.org.replaceAll("-","").slice(-10),16));
  await post("/integrations/telegram/connect",{token:"mock:"+number});
  await post("/integrations/whatsapp/connect",{app_id:number,business_account_id:number,phone_number_id:number,
    graph_api_version:"v0.0",credentials:{access_token:"mock:synthetic-access",app_secret:"mock:synthetic-app-secret",
      verify_token:"mock:synthetic-verify-token",allowed_users:["700"]}});
  await post("/integrations/whatsapp/control",{active:true,sending_enabled:true});
  let id = Date.now();
  for (const channel of ["telegram","whatsapp"]) {
    const current = ++id;
    const body = channel==="telegram" ? {update_id:current,message:{message_id:current,
      from:{id:700,is_bot:false},chat:{id:700,type:"private"},text:sharedQuery}}
      : {user_id:"700",message_id:"synthetic-faq-"+current,text:sharedQuery,action:""};
    await post(`/integrations/${channel}/synthetic-updates`,body);
    await expect.poll(async()=>{
      const list=await (await page.request.get(root+`/conversations?channel=${channel}`)).json();
      if (!list.items?.length) return false;
      const item=await (await page.request.get(root+`/conversations/${list.items[0].id}`)).json();
      return item.messages.some((m:Message)=>m.role==="assistant");
    },{timeout:32000}).toBe(true);
    const list=await (await page.request.get(root+`/conversations?channel=${channel}`)).json();
    const item=await (await page.request.get(root+`/conversations/${list.items[0].id}`)).json();
    const reply = item.messages.at(-1);
    expect.soft(reply).toMatchObject({role:"assistant",content:answer,data:{local:true}});
    console.log(channel,"mock transport",reply?.content);
  }
  const waList = await (await page.request.get(root+"/conversations?channel=whatsapp")).json();
  const waChat = () => page.request.get(root+`/conversations/${waList.items[0].id}`).then(r=>r.json());
  const mixed = "Кӏант. А во сколько закрывается?";
  await post("/integrations/whatsapp/synthetic-updates",{user_id:"700",message_id:"synthetic-mixed-"+(id+1),text:mixed,action:""});
  await expect.poll(async()=> (await waChat()).messages.filter((m:Message)=>m.role==="assistant"&&m.data.local===true).length,
    {timeout:32000}).toBe(2);
  expect((await waChat()).messages.some((m:Message)=>m.role==="customer"&&m.content===mixed)).toBe(true);
  const mixedReply = (await waChat()).messages.at(-1)?.content;
  expect(mixedReply).toBe(answer);
  console.log("mixed technical probe", mixedReply);
  const handoff = "Передайте диалог сотруднику.";
  await send(handoff);
  await expect.poll(async()=> (await chat()).control_mode,{timeout:10000}).toBe("human");
  const inboxTask = async (id:string) => (await (await page.request.get(root+`/conversations/${id}/inbox`)).json()).staff_task;
  const internalTask = await inboxTask(chatID!);
  expect(internalTask).toMatchObject({status:"pending"});
  const retryKey = randomUUID();
  await post(messageRoute,{text:handoff,idempotency_key:retryKey});
  await post(messageRoute,{text:handoff,idempotency_key:retryKey});
  await post(messageRoute,{text:question,idempotency_key:randomUUID()});
  expect(await inboxTask(chatID!)).toEqual(internalTask);
  const localMessages = (await chat()).messages;
  expect(localMessages.filter((m:Message)=>m.data?.handoff_notice)).toHaveLength(1);
  expect(localMessages.at(-1).role).toBe("customer");

  for (const channel of ["telegram","whatsapp"]) {
    const list=await (await page.request.get(root+`/conversations?channel=${channel}`)).json();
    const conversation=list.items[0].id;
    const view=()=>page.request.get(root+`/conversations/${conversation}`).then(r=>r.json());
    const reply = (text:string,event:number)=>channel==="telegram" ? {update_id:event,message:{message_id:event,from:{id:700,is_bot:false},chat:{id:700,type:"private"},text}} :
      {user_id:"700",message_id:"synthetic-handoff-"+event,text,action:""};
    const route=`/integrations/${channel}/synthetic-updates`;
    const current=++id;
    await post(route,reply(handoff,current));
    await expect.poll(async()=> (await view()).control_mode,{timeout:18000}).toBe("human");
    const task=await inboxTask(conversation);
    expect(task).toMatchObject({status:"pending"});
    await post(route,reply(handoff,current));
    await post(route,reply(question,++id));
    await expect.poll(async()=> (await view()).messages.filter((m:Message)=>m.role==="customer").at(-1)?.content,{timeout:18000}).toBe(question);
    expect(await inboxTask(conversation)).toEqual(task);
    const messages=(await view()).messages;
    expect(messages.filter((m:Message)=>m.data?.handoff_notice)).toHaveLength(1);
    expect(messages.at(-1).role).toBe("customer");
    console.log(channel,"handoff, durable task and no automatic follow-up");
  }
  console.log("playground handoff", (await chat()).messages.at(-1).content);
  const orders = await (await page.request.get(root+"/orders")).json();
  expect(orders.items.filter((item:{source:string})=>["telegram","whatsapp"].includes(item.source))).toHaveLength(0);
  await post(messageRoute,{role:"staff",text:"SYNTHETIC: сотрудник принял обращение.",idempotency_key:randomUUID()});
  expect(await inboxTask(chatID!)).toMatchObject({id:internalTask.id,status:"answered"});

  await page.goto(`/dashboard/ai-playground?org=${fixture.org}`);
  await page.getByRole("button",{name:"Новый тестовый диалог"}).click();
  await expect(page).toHaveURL(/[?&]chat=[0-9a-f-]{36}$/);
  const exactID = new URL(page.url()).searchParams.get("chat");
  const exact = await post(`/conversations/${exactID}/messages`,{text:question,idempotency_key:randomUUID()});
  expect(exact.messages.at(-1)).toMatchObject({role:"assistant",content:answer,data:{knowledge_entry_id:draft.id}});
  expect(exact.messages.at(-1).data.local).toBeUndefined();

  await post("/inbox",{});
  await page.goto(`/dashboard/ai-playground?org=${fixture.org}`);
  await page.getByRole("button",{name:"Новый тестовый диалог"}).click();
  await expect(page).toHaveURL(/[?&]chat=[0-9a-f-]{36}$/);
  const reviewedID = new URL(page.url()).searchParams.get("chat");
  const reviewed = await post(`/conversations/${reviewedID}/messages`,{text:sharedQuery,idempotency_key:randomUUID()});
  expect(reviewed.messages.some((m:Message)=>m.role==="assistant"&&m.content===answer)).toBe(false);
});
