import {enrollBrowserOwner} from "./owner-mfa";
import {randomUUID} from "node:crypto";
import {payTestInvoice} from "./synthetic-payment";
import {test,expect} from "@playwright/test";
test("регистрация, Mailpit, сессия, организации, XSS и logout",async({page,request},testInfo)=>{
 test.setTimeout(180000);
 expect(process.env.SMOKE_WEB_URL).toMatch(/^http:\/\/127\.0\.0\.1:[1-9]\d{0,4}$/);
 const email=`browser-${Date.now()}@example.test`;const password="Synthetic-Browser-Password-123!";const badName='<img src=x onerror="window.__xss=1">';
 await page.addInitScript(()=>{(window as unknown as {__xss:number}).__xss=0;});
 const origin=process.env.SMOKE_WEB_URL!;
 expect((await request.post(origin+"/api/v1/auth/register",{headers:{Origin:origin},
   data:{email,password,display_name:"Пользователь",consent_version:process.env.ABA_REGISTRATION_LEGAL_VERSION??"",legal_version:process.env.ABA_REGISTRATION_LEGAL_VERSION??""}})).status()).toBe(202);
 const mailpit=process.env.TEST_MAILPIT_URL??"http://127.0.0.1:8025";let token="";
 await expect.poll(async()=>{const r=await request.get(mailpit+"/api/v1/messages");const data=await r.json();const message=data.messages.find((m:{To:{Address:string}[]})=>m.To.some(t=>t.Address===email));if(!message)return false;const detail=await (await request.get(mailpit+"/api/v1/message/"+message.ID)).json();token=detail.Text.match(/token=([A-Za-z0-9_-]{43})/)?.[1]??"";return token.length===43;},{timeout:15000}).toBe(true);
 await page.goto(`/verify-email#token=${token}`);await expect(page.getByLabel("Код подтверждения")).toHaveValue(token);await expect(page).toHaveURL(/\/verify-email$/);await page.getByRole("button",{name:"Подтвердить email",exact:true}).click();await expect(page.getByRole("heading",{name:"Email подтверждён"})).toBeVisible();
 await page.goto("/login?method=password");await page.getByLabel("Email",{exact:true}).fill(email);await page.getByLabel("Пароль",{exact:true}).fill(password);await page.getByRole("button",{name:"Войти",exact:true}).click();await expect(page).toHaveURL(/\/dashboard$/);await expect(page.getByRole("heading",{name:"Создайте первую организацию"})).toBeVisible();
 const cookies=await page.context().cookies();const session=cookies.find(c=>c.name==="aba_session");expect(session?.httpOnly).toBe(true);expect(session?.sameSite).toBe("Lax");expect(await page.evaluate(()=>localStorage.length)).toBe(0);
 await page.reload();await expect(page.getByRole("heading",{name:"Начнём с вашей организации",exact:true})).toBeVisible();
 const headers={Origin:new URL(page.url()).origin,"X-CSRF-Token":cookies.find(c=>c.name==="aba_csrf")?.value??""};
 const normal=await page.request.post("/api/v1/organizations",{headers,data:{name:badName,timezone:"Europe/Moscow"}});
 expect(normal.status()).toBe(201);
 await enrollBrowserOwner(page,email,password);
 headers["X-CSRF-Token"]=(await page.context().cookies()).find(c=>c.name==="aba_csrf")?.value??"";
 await page.goto(`/dashboard?org=${(await normal.json()).id}`);await expect(page.getByRole("heading",{name:badName,exact:true})).toBeVisible();expect(await page.evaluate(()=>(window as unknown as {__xss:number}).__xss)).toBe(0);await expect(page.locator(".module-card img")).toHaveCount(0);
 await page.getByRole("navigation",{name:"Основные разделы"}).getByRole("link",{name:"Настройки",exact:true}).click();await page.getByLabel("Название организации").fill("Магазин после редактирования");await page.getByRole("button",{name:"Сохранить настройки"}).click();await expect(page.getByRole("status").filter({hasText:"Настройки сохранены"})).toBeVisible();
 await page.goto("/dashboard/organizations");await expect(page.getByRole("heading",{name:"Магазин после редактирования"})).toBeVisible();await page.screenshot({path:testInfo.outputPath("organizations.png"),fullPage:true});

 // Stage 4: real catalog through BFF, two tabs, two organizations, no fixtures in UI.
 const orgResponse=await page.request.get("/api/v1/organizations");const own=(await orgResponse.json()).items[0].id;
 await page.goto(`/dashboard/categories?org=${own}`);await page.getByLabel("Новая категория").fill("Смартфоны");await page.getByRole("button",{name:"Создать категорию"}).click();await expect(page.getByLabel("Название категории")).toHaveValue("Смартфоны");
 await page.goto(`/dashboard/products/new?org=${own}`);await page.getByLabel("Название",{exact:true}).fill("Galaxy <img src=x onerror=alert(1)>");await page.getByLabel("Бренд",{exact:true}).fill("Samsung");await page.getByLabel("SKU",{exact:true}).fill("S25-BROWSER");await page.getByLabel("Цена, ₽").fill("12345,67");await page.getByLabel("Категория",{exact:true}).selectOption({label:"Смартфоны"});await page.getByRole("button",{name:"Сохранить товар"}).click();await expect(page).toHaveURL(/products\/[0-9a-f-]{36}\?org=/);await expect(page.getByRole("heading",{name:"S25-BROWSER · Основной"})).toBeVisible();
 const productURL=page.url();const variantCard=page.locator("section.module-card").filter({has:page.getByRole("heading",{name:"S25-BROWSER · Основной"})});await expect(variantCard.getByLabel("Цена, ₽")).toHaveValue("12345.67");await expect(page.locator("main img")).toHaveCount(0);
 await page.getByRole("button",{name:"Опубликовать",exact:true}).click();await expect(page.getByText("Статус: Опубликован",{exact:true})).toBeVisible();
 const secondTab=await page.context().newPage();await secondTab.goto(productURL);
 await page.getByLabel("Новый остаток").fill("7");await page.getByLabel("Причина",{exact:true}).fill("Начальная сверка");await page.getByRole("button",{name:"Скорректировать",exact:true}).click();await expect(page.getByText(/Доступно 7, резерв 0/)).toBeVisible();
 await secondTab.getByLabel("Новый остаток").fill("8");await secondTab.getByLabel("Причина",{exact:true}).fill("Устаревшая вкладка");await secondTab.getByRole("button",{name:"Скорректировать",exact:true}).click();await expect(secondTab.locator("main").getByRole("alert")).toContainText("Данные изменились");await secondTab.close();
 await variantCard.getByLabel("Цена, ₽").fill("-1");await page.getByRole("button",{name:"Сохранить вариант",exact:true}).click();await expect(page.locator("main").getByRole("alert")).toContainText("Цена:");
 await variantCard.getByLabel("Цена, ₽").fill("13000.01");await variantCard.getByRole("button",{name:"Добавить характеристику"}).click();await variantCard.getByLabel("Характеристика 1",{exact:true}).fill("memory");await variantCard.getByLabel("Значение 1",{exact:true}).fill("256GB");await page.getByRole("button",{name:"Сохранить вариант",exact:true}).click();await expect(variantCard.getByLabel("Цена, ₽")).toHaveValue("13000.01");
 await page.goto(`/dashboard/inventory?org=${own}`);await expect(page.getByRole("heading",{name:"История корректировок"})).toBeVisible();await expect(page.getByText(/Начальная сверка ·/)).toBeVisible();
 await page.goto(`/dashboard/products?org=${own}`);await page.getByLabel("Поиск",{exact:true}).fill("S25-BROWSER");await page.getByLabel("Статус",{exact:true}).selectOption("active");await page.getByLabel("Наличие",{exact:true}).selectOption("in_stock");await page.getByRole("button",{name:"Найти",exact:true}).click();await expect(page.getByRole("link",{name:"Galaxy <img src=x onerror=alert(1)>"})).toBeVisible();
 expect((await page.request.post("/api/v1/organizations",{headers,data:{name:"Второй тестовый магазин",timezone:"Europe/Moscow"}})).status()).toBe(201);
 await page.goto(`/dashboard/products?org=${own}`);await page.getByLabel("Активный магазин").selectOption({label:"Второй тестовый магазин"});await expect(page.getByRole("heading",{name:"Добавьте первый товар",exact:true})).toBeVisible();await expect(page.getByRole("link",{name:"Galaxy <img src=x onerror=alert(1)>"})).toHaveCount(0);
 await page.getByLabel("Активный магазин").selectOption(own);await expect(page.getByRole("link",{name:"Galaxy <img src=x onerror=alert(1)>"})).toBeVisible();
 await page.setViewportSize({width:390,height:844});expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
 await page.goto(productURL);page.once("dialog",dialog=>dialog.accept());await page.getByRole("button",{name:"Архивировать",exact:true}).click();await expect(page.getByText("Статус: В архиве",{exact:true})).toBeVisible();await expect(page.getByRole("button",{name:"Сохранить вариант"})).toHaveCount(0);
 await page.goto(`/dashboard/products/00000000-0000-0000-0000-000000000000?org=${own}`);await expect(page.getByRole("heading",{name:"Товар недоступен"})).toBeVisible();

 // Stage 5: sandbox is separate from the ordinary store, and every order is explicit.
 await page.goto(`/dashboard/ai-playground?org=${own}`);await expect(page.getByText(/Тестовый чат и заявки не используют его склад/)).toBeVisible();await page.getByLabel("Название тестового магазина").fill("Изолированный тестовый магазин");await page.getByRole("button",{name:"Создать тестовый магазин",exact:true}).click();await expect(page).toHaveURL(/dashboard\/products\?org=/);
 const sandbox=new URL(page.url()).searchParams.get("org")!;expect(sandbox).not.toBe(own);
 await page.goto(`/dashboard/ai-settings?org=${sandbox}`);
 const teamURL=`/api/v1/organizations/${sandbox}/agent-team`;
 const profileURL=`/api/v1/organizations/${sandbox}/agent-business-profile`;
 const previous=(await (await page.request.get(teamURL)).json()).profile;
 const update={model:"trade",industry:"building_materials",revision:previous.revision};
 expect((await page.request.patch(profileURL,{headers:{Origin:new URL(page.url()).origin},data:update})).status()).toBe(403);
 await page.getByLabel("Выбор отрасли").selectOption("building_materials");
 await page.getByRole("button",{name:"Сохранить отрасль",exact:true}).click();
 await expect(page.getByText("Отрасль сохранена.")).toBeVisible();
 await expect.poll(async()=>(await (await page.request.get(teamURL)).json()).profile.industry).toBe("building_materials");
 await page.reload();
 await expect(page.getByLabel("Выбор отрасли")).toHaveValue("building_materials");
 const profileCSRF=(await page.context().cookies()).find(c=>c.name==="aba_csrf")?.value??"";
 expect((await page.request.patch(profileURL,{headers:{Origin:new URL(page.url()).origin,"X-CSRF-Token":profileCSRF},data:update})).status()).toBe(409);
 await page.getByLabel("Выбор отрасли").selectOption(previous.industry);
 await page.getByRole("button",{name:"Сохранить отрасль",exact:true}).click();
 await expect.poll(async()=>(await (await page.request.get(teamURL)).json()).profile.industry).toBe(previous.industry);
 await page.goto(`/dashboard/products/new?org=${sandbox}`);await page.getByLabel("Название",{exact:true}).fill("Синтетический PLAY5");await page.getByLabel("SKU",{exact:true}).fill("PLAY5");await page.getByLabel("Цена, ₽").fill("1000.05");await page.getByRole("button",{name:"Сохранить товар"}).click();await expect(page).toHaveURL(/products\/[0-9a-f-]{36}\?org=/);await page.getByLabel("Новый остаток").fill("3");await page.getByLabel("Причина",{exact:true}).fill("Синтетическая ручная сверка");await page.getByRole("button",{name:"Скорректировать"}).click();await expect(page.getByText(/Доступно 3, резерв 0/)).toBeVisible();await page.getByRole("button",{name:"Опубликовать",exact:true}).click();await expect(page.getByText("Статус: Опубликован",{exact:true})).toBeVisible();const sandboxProductURL=page.url();
 const playground=`/dashboard/ai-playground?org=${sandbox}`;
 const submitProductQuestion=async()=>{
   await page.goto(playground);
   await expect(page.getByText("Симуляция · ответы по тестовому каталогу",{exact:true})).toBeVisible();
   await page.getByRole("button",{name:"Новый тестовый диалог",exact:true}).click();
   await expect(page).toHaveURL(/chat=/);
   await page.getByLabel("Сообщение",{exact:true}).fill("Есть PLAY5?");
   const reply=page.waitForResponse(r=>r.url().includes("/messages")&&r.request().method()==="POST");
   await page.getByRole("button",{name:"Отправить сообщение",exact:true}).click();
   const response=await reply;
   expect(response.status()).toBe(200);
   return response.json();
 };
 const billing=`/api/v1/organizations/${sandbox}/agent-billing`;
 expect((await (await page.request.get(billing)).json()).active_products).toEqual([]);
 const denied=await submitProductQuestion();
 const deniedChat=new URL(page.url()).searchParams.get("chat");
 expect(deniedChat).toBeTruthy();
 expect(denied.control_mode).toBe("human");
 expect(denied.messages).toEqual(expect.arrayContaining([expect.objectContaining({role:"system",content:"Доступ агента поддержки не активен. Диалог передан сотруднику."})]));
 expect(denied.messages.some((m:{role:string})=>m.role==="assistant")).toBe(false);
 const issued=await page.request.post(billing,{headers,data:{action:"invoice",offer_version:process.env.ABA_REGISTRATION_LEGAL_VERSION,request_key:randomUUID(),product_codes:["CUSTOMER_SUPPORT"]}});
 expect(issued.ok()).toBe(true);
 const {invoices:[invoice]}=await issued.json();
 expect(invoice.status).toBe("pending");
 await payTestInvoice(request,sandbox,invoice);
 await expect.poll(async()=>(await (await page.request.get(billing)).json()).active_products).toEqual(["CUSTOMER_SUPPORT"]);

 const sentBody=await submitProductQuestion();
 const chatURL=page.url();
 expect(new URL(chatURL).searchParams.get("chat")).not.toBe(deniedChat);
 const persistedHandoff=await page.request.get(`/api/v1/organizations/${sandbox}/conversations/${deniedChat}`);
 expect((await persistedHandoff.json()).control_mode).toBe("human");
 expect(sentBody.control_mode).toBe("agent");expect(sentBody.messages.some((m:{role:string})=>m.role==="assistant")).toBe(true);await expect(page.locator(".chat-history .assistant")).toContainText("MOCK");await expect(page.getByRole("button",{name:"Выбрать PLAY5",exact:true})).toBeVisible();
 const getStock=async()=>{const result=await (await page.request.get(`/api/v1/organizations/${sandbox}/inventory`)).json();return result.items[0];};expect((await getStock()).quantity_reserved).toBe(0);
 let checkPriceConflict=true;
 const createRequest=async()=>{await page.getByRole("button",{name:"Выбрать PLAY5",exact:true}).click();await page.getByRole("button",{name:"Обновить предложение цены",exact:true}).click();await expect(page.getByRole("heading",{name:"Предложение на 5 минут"})).toBeVisible();await expect(page.getByRole("button",{name:"Подтверждаю создание тестовой заявки"})).toBeDisabled();if(checkPriceConflict){checkPriceConflict=false;const priceTab=await page.context().newPage();await priceTab.goto(sandboxProductURL);const variant=priceTab.locator("section.module-card").filter({has:priceTab.getByRole("heading",{name:"PLAY5 · Основной"})});await variant.getByLabel("Цена, ₽").fill("1100.05");const changedPrice=priceTab.waitForResponse(r=>r.url().includes("/variants/")&&r.request().method()==="PATCH");await priceTab.getByRole("button",{name:"Сохранить вариант",exact:true}).click();expect((await changedPrice).status()).toBe(200);await priceTab.close();await page.getByLabel("Согласен с позициями и ценой этой тестовой заявки").check();await page.getByRole("button",{name:"Подтверждаю создание тестовой заявки"}).click();await expect(page.locator("main").getByRole("alert")).toContainText("Цена или характеристики изменились");const pending=await (await page.request.get(`/api/v1/organizations/${sandbox}/orders`)).json();expect(pending.items).toHaveLength(0);await page.getByRole("button",{name:"Обновить предложение цены"}).click();await expect(page.getByText(/Итого:.*1.100,05/)).toBeVisible();await expect(page.getByLabel("Согласен с позициями и ценой этой тестовой заявки")).not.toBeChecked();}
 await page.getByLabel("Согласен с позициями и ценой этой тестовой заявки").check();await page.getByRole("button",{name:"Подтверждаю создание тестовой заявки"}).click();await expect(page.locator("main").getByRole("status")).toContainText("Резерва нет");await page.getByRole("link",{name:"Открыть заявку",exact:true}).click();await expect(page).toHaveURL(/dashboard\/orders\/[0-9a-f-]{36}/);await expect(page.getByText(/Ожидает сотрудника/)).toBeVisible();};
 await createRequest();expect((await getStock()).quantity_reserved).toBe(0);
 // Cancelling the accessible confirmation must leave the staff-approved reserve untouched.
 const confirmOrder=page.getByRole("button",{name:"Подтвердить и зарезервировать",exact:true});
 await confirmOrder.click();const confirmation=page.getByRole("dialog");
 await expect(confirmation.getByRole("button",{name:"Вернуться",exact:true})).toBeFocused();
 await page.keyboard.press("Shift+Tab");await expect(confirmation.getByRole("button",{name:"Подтвердить и зарезервировать",exact:true})).toBeFocused();
 await page.keyboard.press("Tab");await expect(confirmation.getByRole("button",{name:"Вернуться",exact:true})).toBeFocused();
 await page.keyboard.press("Escape");await expect(confirmation).toHaveCount(0);await expect(confirmOrder).toBeFocused();expect((await getStock()).quantity_reserved).toBe(0);
 await page.getByRole("button",{name:"Подтвердить и зарезервировать",exact:true}).click();await page.getByRole("dialog").getByRole("button",{name:"Подтвердить и зарезервировать",exact:true}).click();await expect(page.getByText(/Подтверждена · резерв выполнен/)).toBeVisible();expect((await getStock()).quantity_on_hand).toBe(3);expect((await getStock()).quantity_reserved).toBe(1);
 await page.getByRole("button",{name:"Отменить и освободить резерв",exact:true}).click();await page.getByRole("dialog").getByRole("button",{name:"Отменить и освободить резерв",exact:true}).click();await expect(page.getByText(/Отменена/)).toBeVisible();expect((await getStock()).quantity_reserved).toBe(0);
 await page.goto(chatURL);await createRequest();await page.getByRole("button",{name:"Подтвердить и зарезервировать",exact:true}).click();await page.getByRole("dialog").getByRole("button",{name:"Подтвердить и зарезервировать",exact:true}).click();await expect(page.getByText(/Подтверждена · резерв выполнен/)).toBeVisible();await page.getByRole("button",{name:"Завершить продажу",exact:true}).click();await page.getByRole("dialog").getByRole("button",{name:"Завершить продажу",exact:true}).click();await expect(page.getByText(/Выполнена/)).toBeVisible();expect((await getStock()).quantity_on_hand).toBe(2);expect((await getStock()).quantity_reserved).toBe(0);
 await page.goto(`/dashboard/orders?org=${sandbox}`);await expect(page.getByLabel("Список заказов").getByText("Выполнена",{exact:true})).toBeVisible();
 await page.goto(chatURL);await page.getByRole("button",{name:"Передать сотруднику",exact:true}).click();await expect(page.getByText(/Передано сотруднику — автоответы остановлены/)).toBeVisible();const replies=await page.locator(".chat-history .assistant").count();await page.getByLabel("Сообщение",{exact:true}).fill("PLAY5 после handoff");await page.getByRole("button",{name:"Отправить сообщение",exact:true}).click();await expect(page.getByText("PLAY5 после handoff",{exact:true})).toBeVisible();await expect(page.locator(".chat-history .assistant")).toHaveCount(replies);
 const ordinary=await (await page.request.get(`/api/v1/organizations/${own}/inventory`)).json();expect(ordinary.items.every((row:{quantity_reserved:number})=>row.quantity_reserved===0)).toBe(true);

 // Stage 6: isolated mock Telegram transport, same authenticated BFF.
 const dpa=await page.request.post("/api/v1/auth/privacy",{headers,data:{
   kind:"dpa",scope:sandbox,version:process.env.ABA_REGISTRATION_LEGAL_VERSION,accepted:true,
 }});
 expect(dpa.ok()).toBe(true);
 const botId=Date.now();
 await page.goto(`/dashboard/integrations/telegram?org=${sandbox}`);
 await expect(page.getByRole("heading",{name:"Telegram · тестовая интеграция",exact:true})).toBeVisible();
 await page.getByLabel("Данные подключения (например, mock:10001)").fill(`mock:${botId}`);
 await page.getByRole("button",{name:"Проверить и подключить",exact:true}).click();
 await expect(page.getByText(new RegExp(`@mock_shop_${botId}_bot`))).toBeVisible();
 const botStatus=async()=>await (await page.request.get(`/api/v1/organizations/${sandbox}/integrations/telegram`)).json();
 const pushTelegram=async(update:number,text:string,callback="")=>{await page.getByLabel("Номер события (уникальный, по порядку)").fill(String(update));await page.getByLabel("Сообщение",{exact:true}).fill(text);await page.getByLabel("Код действия (пусто для сообщения)").fill(callback);await page.getByRole("button",{name:"Сохранить событие",exact:true}).click();await expect(page.getByRole("status")).toContainText(/Событие надёжно сохранено|Повторное событие/);};
 await pushTelegram(101,"Есть PLAY5?");
 await expect.poll(async()=>{const st=await botStatus();return st.integration.deliveries.some((d:{payload:{text?:string}})=>d.payload.text?.includes("1100.05 RUB"));},{timeout:15000}).toBe(true);
 const beforeTelegramOrders=await (await page.request.get(`/api/v1/organizations/${sandbox}/orders`)).json();expect(beforeTelegramOrders.items.filter((o:{source:string})=>o.source==="telegram")).toHaveLength(0);
 const st=await botStatus();const offered=st.integration.deliveries.flatMap((d:{payload:{reply_markup?:{inline_keyboard:{callback_data:string}[][]}}})=>d.payload.reply_markup?.inline_keyboard.flat()??[]).find((b:{callback_data:string})=>b.callback_data.startsWith("offer:"));expect(offered).toBeTruthy();
 await pushTelegram(102,"",offered.callback_data);
 await expect.poll(async()=>{const st=await botStatus();return st.integration.deliveries.some((d:{payload:{reply_markup?:{inline_keyboard:{callback_data:string}[][]}}})=>d.payload.reply_markup?.inline_keyboard.flat().some(b=>b.callback_data.startsWith("confirm:")));},{timeout:15000}).toBe(true);
 const quoted=await botStatus();const confirmButton=quoted.integration.deliveries.flatMap((d:{payload:{reply_markup?:{inline_keyboard:{callback_data:string}[][]}}})=>d.payload.reply_markup?.inline_keyboard.flat()??[]).find((b:{callback_data:string})=>b.callback_data.startsWith("confirm:"));
 await pushTelegram(103,"",confirmButton.callback_data);
 await expect.poll(async()=>{const orders=await (await page.request.get(`/api/v1/organizations/${sandbox}/orders`)).json();return orders.items.filter((o:{source:string})=>o.source==="telegram").length;},{timeout:15000}).toBe(1);expect((await getStock()).quantity_reserved).toBe(0);
 await pushTelegram(103,"",confirmButton.callback_data);await expect(page.getByRole("status")).toContainText("Повторное событие");
 const tgConversations=await (await page.request.get(`/api/v1/organizations/${sandbox}/conversations`)).json();const tgChat=tgConversations.items.find((c:{channel:string})=>c.channel==="telegram");expect(tgChat).toBeTruthy();
 await page.goto(`/dashboard/conversations?org=${sandbox}&chat=${tgChat.id}`);await expect(page.locator(".chat-history .assistant")).toHaveCount(3);await expect(page.locator(".chat-history .assistant")).toContainText(["MOCK","MOCK","MOCK"]);await page.getByRole("button",{name:"Передать сотруднику",exact:true}).click();await expect(page.getByText(/Передано сотруднику — автоответы остановлены/)).toBeVisible();await page.getByLabel("Сообщение",{exact:true}).fill("Ответ Telegram сотрудника — синтетический");await page.getByRole("button",{name:"Отправить сообщение",exact:true}).click();await expect(page.getByText("Ответ Telegram сотрудника — синтетический",{exact:true})).toBeVisible();
 await page.goto(`/dashboard/integrations/telegram?org=${sandbox}`);await expect.poll(async()=>{const st=await botStatus();return st.integration.deliveries.some((d:{payload:{text?:string};status:string})=>d.payload.text==="Ответ Telegram сотрудника — синтетический"&&d.status==="sent");},{timeout:15000}).toBe(true);
 page.once("dialog",d=>d.accept());await page.getByRole("button",{name:"Отключить",exact:true}).click();await expect(page.getByText(new RegExp(`@mock_shop_${botId}_bot.*Отключён`))).toBeVisible();

 // Stage 7: real settings BFF, zero budget, no external activation.
 await page.goto(`/dashboard/ai-settings?org=${sandbox}`);
 await expect(page.getByRole("heading",{name:"AI-ассистент",level:1,exact:true})).toBeVisible();
 await page.getByText("Подключение и расходы",{exact:true}).click();
 await expect(page.getByText(/Провайдер: NOT SELECTED/)).toBeVisible();
 await expect(page.getByText(/Live E2E: NOT RUN/)).toBeVisible();
 await expect(page.getByText(/Общий лимит:/)).toContainText("0 RUB");
 await page.getByRole("button",{name:"Отключить автоматические ответы",exact:true}).click();
 await expect(page.getByRole("button",{name:"Разрешить тестовые ответы",exact:true})).toBeVisible();
 await page.getByRole("button",{name:"Разрешить тестовые ответы",exact:true}).click();
 await expect(page.getByRole("button",{name:"Отключить автоматические ответы",exact:true})).toBeVisible();
 const savedCookies=await page.context().cookies();const csrf=savedCookies.find(c=>c.name==="aba_csrf")?.value??"";
 const refused=await page.request.post(`/api/v1/organizations/${sandbox}/integrations/telegram/live-operations`,{headers:{"Origin":new URL(page.url()).origin,"X-CSRF-Token":csrf},data:{operation:"webhook_info",confirm_external_request:true}});
 expect(refused.status()).toBe(403);
 await page.route(`**/api/v1/organizations/${sandbox}/ai-settings`,route=>route.fulfill({status:409,contentType:"application/json",body:JSON.stringify({error:{message:"Настройки изменились"}})}));
 await page.getByRole("button",{name:"Отключить автоматические ответы",exact:true}).click();
 await expect(page.locator("main").getByRole("alert")).toContainText("Настройки изменились");
 await page.unroute(`**/api/v1/organizations/${sandbox}/ai-settings`);
 await page.locator(".profile-menu summary").click();await page.getByRole("button",{name:"Выйти",exact:true}).click();await expect(page).toHaveURL(/\/login$/);await page.goto("/dashboard/settings");await expect(page).toHaveURL(/\/login$/);
});
