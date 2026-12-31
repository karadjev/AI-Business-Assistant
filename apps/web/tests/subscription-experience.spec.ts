import {enrollBrowserOwner} from "./owner-mfa";
import {test,expect} from "@playwright/test";
import {createHmac,randomUUID} from "node:crypto";
import {execFileSync} from "node:child_process";

const base = process.env.SMOKE_WEB_URL ?? "";
const fixtureBinary = process.env.ABA_BROWSER_FIXTURE_BIN;
const paymentAPI = process.env.ABA_TEST_PAYMENT_API ?? "";
test.skip(!fixtureBinary || !/^http:\/\/127\.0\.0\.1:\d+$/.test(base) ||
  !/^http:\/\/127\.0\.0\.1:\d+$/.test(paymentAPI), "Requires the isolated browser and test payments fixture");

test("public pricing, saved selection, and signed test payment",async({page,request},testInfo)=>{
  test.setTimeout(75_000);
  const fixture = JSON.parse(execFileSync(fixtureBinary!,["demo",randomUUID()],{encoding:"utf8"}));
  await page.emulateMedia({colorScheme:"dark"});
  await page.goto("/pricing");
  const agents = page.getByRole("group",{name:"AI-агенты"});
  const total = page.getByRole("region",{name:"Итог подписки"}).getByRole("status");
  const boxes = agents.getByRole("checkbox");
  await expect(boxes).toHaveCount(7);
  for(const [index,price] of ["2 990","5 980","8 970","11 960","14 950","17 940","20 930"].entries()){
    await boxes.nth(index).check();
    await expect(total).toContainText(new RegExp(price.replace(" ","\\s")));
  }
  await expect(page.getByRole("button",{name:/Выбрать полный пакет и сэкономить/})).toBeVisible();
  await page.getByRole("radio",{name:/Полный бизнес/}).check();
  await expect(total).toContainText(/18\s000/);
  await expect(page.getByText(/Онлайн-оплата пока недоступна/)).toBeVisible();
  await page.getByRole("button",{name:/Тема: как в системе/}).click();
  await page.getByRole("button",{name:/Тема: светлая/}).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme","dark");
  await page.screenshot({path:testInfo.outputPath("pricing-desktop.png"),fullPage:true,animations:"disabled"});
  await page.setViewportSize({width:768,height:1024});
  expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(768);
  await expect(total).toContainText(/18\s000/);
  await page.evaluate(()=>localStorage.setItem("aba-theme","light"));
  await page.setViewportSize({width:390,height:844});
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("data-theme","light");
  await expect(total).toContainText(/18\s000/);
  expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await page.screenshot({path:testInfo.outputPath("pricing-mobile.png"),fullPage:true,animations:"disabled"});
  await page.getByRole("main").getByRole("link",{name:"Зарегистрироваться"}).click();
  await expect(page).toHaveURL(/\/register$/);
  await page.goto("/login?method=password");
  await page.getByLabel("Email",{exact:true}).fill(fixture.owner.email);
  await page.getByLabel("Пароль",{exact:true}).fill(fixture.owner.password);
  await page.getByRole("button",{name:"Войти",exact:true}).click();
  await expect(page.getByRole("heading",{name:"Двухфакторная защита"})).toBeVisible();
  await enrollBrowserOwner(page, fixture.owner.email, fixture.owner.password);
  await page.getByRole("link",{name:"Продолжить выбор подписки"}).click();
  await expect(page.getByRole("radio",{name:/Полный бизнес/})).toBeChecked();
  const review = page.getByRole("button",{name:"Проверить и оформить тестовый счёт"});
  await page.getByRole("radio",{name:/Индивидуальная/}).check();
  await expect(total).toContainText(/20\s930/);
  for(const box of await page.getByRole("group",{name:"AI-агенты"}).getByRole("checkbox").all()) await box.uncheck();
  await expect(review).toBeDisabled();
  await page.getByRole("radio",{name:/Полный бизнес/}).check();
  await review.click();
  await page.getByRole("button",{name:"Отменить оформление"}).click();
  await expect(page.getByText("Оформление отменено. Счёт не создан.")).toBeVisible();
  const orgAPI = `/api/v1/organizations/${fixture.org}`;
  const billingPath = orgAPI + "/agent-billing";
  expect((await (await page.request.get(billingPath)).json()).invoices).toHaveLength(0);

  async function recordIDs(endpoint:string) {
    const response = await page.request.get(orgAPI + endpoint);
    expect(response.ok()).toBe(true);
    const {items} = await response.json() as {items:{id:string}[]};
    expect(items.length).toBeGreaterThan(0);
    return items.map(item=>item.id).sort();
  }
  const products = await recordIDs("/products");
  const conversations = await recordIDs("/conversations");

  await review.click();
  await expect(page.getByRole("button",{name:"Создать тестовый счёт"})).toBeDisabled();
  await page.getByRole("checkbox",{name:/Принимаю.*оферту/}).check();
  await page.getByRole("button",{name:"Создать тестовый счёт"}).click();
  await expect(page.getByText(/Ожидает платежа/)).toBeVisible();
  const {invoices:[invoice]} = await (await page.request.get(billingPath)).json();
  expect(invoice).toMatchObject({amount:1800000,status:"pending"});
  const commands = await page.context().newPage();
  await commands.goto(`/dashboard/command?org=${fixture.org}`);
  await expect(commands.getByText(/Нет действий, доступных по текущей подписке/)).toBeVisible();
  await expect(commands.getByTestId("agent-task-operation")).toHaveCount(0);
  const event={event_id:randomUUID(),organization_id:fixture.org,invoice_id:invoice.id,kind:"capture",currency:"RUB",amount_kopecks:invoice.amount};
  const key=Buffer.from(process.env.ABA_TEST_PAYMENT_KEY_HEX!,"hex");
  expect(key).toHaveLength(32);
  async function callback(data:typeof event){
    const raw=JSON.stringify(data);
    return request.post(paymentAPI+"/api/v1/webhooks/test-agent-payments",{
      data:raw,headers:{"Content-Type":"application/json","X-ABA-Payment-Signature":createHmac("sha256",key).update(raw).digest("hex")},
    });
  }
  expect((await callback({...event,amount_kopecks:1})).status()).toBe(422);
  expect((await (await page.request.get(billingPath)).json()).invoices[0].status).toBe("pending");
  expect(await (await callback(event)).json()).toEqual({applied:true});
  expect(await (await callback(event)).json()).toEqual({applied:false});
  await page.getByRole("button",{name:"Обновить счета"}).click();
  await expect(page.getByText("Полный бизнес",{exact:true}).first()).toBeVisible();
  await expect(page.getByText(/Активные агенты:/)).toContainText("Управление бизнесом");
  await expect(page.getByText(/Оплаченный период до/)).toBeVisible();
  expect((await (await page.request.get(billingPath)).json()).active_products).toHaveLength(7);
  await commands.reload();
  await expect(commands.getByTestId("agent-task-operation")).toBeVisible();
  await expect(commands.getByRole("option",{name:/Финансы · получить сводку/})).toHaveCount(1);
  expect(await recordIDs("/products")).toEqual(products);
  expect(await recordIDs("/conversations")).toEqual(conversations);
});
