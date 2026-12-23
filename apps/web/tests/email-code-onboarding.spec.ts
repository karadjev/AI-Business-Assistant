import {randomUUID} from "node:crypto";
import {expect, test} from "@playwright/test";

const sink = process.env.TEST_MAILPIT_URL ?? "";
const base = process.env.SMOKE_WEB_URL ?? "";
test.skip(!/^http:\/\/127\.0\.0\.1:\d+$/.test(base) || !/^http:\/\/127\.0\.0\.1:\d+$/.test(sink),
  "Requires isolated backend and a loopback Mailpit");

test("mobile email code signup preserves selection and onboarding progress", async ({page,request},testInfo) => {
  const email = `email-code-${randomUUID()}@example.test`;
  await page.setViewportSize({width:390,height:844});
  await page.emulateMedia({colorScheme:"dark"});
  await page.goto("/pricing");
  const total = page.getByRole("region",{name:"Итог подписки"}).getByRole("status");
  await page.getByRole("radio",{name:/Полный бизнес/}).check();
  await expect(total).toContainText(/18\s000/);
  await page.getByRole("main").getByRole("link",{name:"Зарегистрироваться"}).click();
  await expect(page.getByLabel("Пароль",{exact:true})).toHaveCount(0);
  await expect(page.getByRole("checkbox",{name:/согласие на обработку/})).not.toBeChecked();
  await page.getByLabel("Email",{exact:true}).focus();
  await page.keyboard.press("Tab");
  await expect(page.getByRole("link",{name:"Пользовательское соглашение",exact:true})).toBeFocused();
  await page.screenshot({path:testInfo.outputPath("registration-mobile.png"),fullPage:true});
  await page.setViewportSize({width:1280,height:900});await page.emulateMedia({colorScheme:"light"});
  await page.screenshot({path:testInfo.outputPath("registration-desktop.png"),fullPage:true});
  await page.setViewportSize({width:390,height:844});await page.emulateMedia({colorScheme:"dark"});
  await page.getByRole("checkbox",{name:/согласие на обработку/}).check();
  await page.getByLabel("Email",{exact:true}).fill(email);
  await page.getByRole("button",{name:"Получить код"}).click();
  const codeEntry = page.getByRole("textbox",{name:"Код из письма"});
  await expect(codeEntry).toBeFocused();
  await expect(codeEntry).toHaveAttribute("autocomplete","one-time-code");
  await expect(page.getByRole("button",{name:/Отправить повторно через/})).toBeDisabled();
  let code = "";
  await expect.poll(async () => {
    const response = await request.get(sink+"/api/v1/messages");
    const list = await response.json() as {messages:{ID:string;To:{Address:string}[]}[]};
    const message = list.messages.find(item => item.To.some(to => to.Address===email));
    if (!message) return false;
    const detail = await (await request.get(sink+"/api/v1/message/"+message.ID)).json() as {Text:string};
    code = detail.Text.match(/\b[0-9]{6}\b/)?.[0] ?? "";
    return code.length === 6;
  },{timeout:15000}).toBe(true);
  await page.screenshot({path:testInfo.outputPath("email-code-dark-mobile.png"),fullPage:true,animations:"disabled"});
  await codeEntry.evaluate((input, value) => {
    const data = new DataTransfer();
    data.setData("text",value.slice(0,3)+" "+value.slice(3));
    input.dispatchEvent(new ClipboardEvent("paste",{clipboardData:data,bubbles:true,cancelable:true}));
  },code);
  await expect(codeEntry).toHaveValue(code);
  await page.getByRole("button",{name:"Подтвердить код"}).click();
  await page.getByRole("checkbox",{name:/Принимаю пользовательское/}).check();
  await page.getByRole("button",{name:"Подтвердить код"}).click();
  await expect(page).toHaveURL(/\/dashboard$/);
  await expect(page.getByText("Выбран тариф «Полный бизнес»")).toBeVisible();
  expect((await (await page.request.get("/api/v1/organizations")).json()).items).toHaveLength(0);
  await page.getByRole("button",{name:"Настроить бизнес",exact:true}).click();
  await page.getByLabel("Чем занимается ваш бизнес").fill("Продаём электронику и компьютерные аксессуары");
  await page.getByRole("button",{name:"Подобрать настройки"}).click();
  await expect(page.getByLabel("Сфера деятельности")).toHaveValue("electronics");
  await expect.poll(async () => (await (await page.request.get("/api/v1/auth/onboarding")).json()).status).toBe("draft");
  await page.reload();
  await expect(page.getByLabel("Чем занимается ваш бизнес")).toHaveValue("Продаём электронику и компьютерные аксессуары");
  await page.getByRole("button",{name:"Настроить позже"}).click();
  await expect(page.getByText("Настройка отложена.")).toBeVisible();
  await page.reload();
  await page.getByRole("button",{name:"Продолжить настройку"}).click();
  await expect(page.getByLabel("Чем занимается ваш бизнес")).toHaveValue("Продаём электронику и компьютерные аксессуары");
  await page.getByLabel("Сфера деятельности").selectOption("electronics");
  await page.getByRole("button",{name:"Подтвердить профиль"}).click();
  await expect(page.getByText("Профиль сохранён · Электроника")).toBeVisible();
  expect((await (await page.request.get("/api/v1/organizations")).json()).items).toHaveLength(0);
  expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await page.emulateMedia({colorScheme:"light"});
  await page.setViewportSize({width:1280,height:900});
  await page.screenshot({path:testInfo.outputPath("onboarding-light.png"),fullPage:true,animations:"disabled"});
  await page.goto("/dashboard/settings");
  await page.getByRole("button",{name:"Доступ к данным",exact:true}).click();
  await expect(page.getByText(/Доступ к данным · Получен/)).toBeVisible();
  await page.getByRole("button",{name:/Принять · Согласие на рекламные/}).click();
  await page.getByRole("button",{name:/Отозвать · Согласие на рекламные/}).click();
  await expect(page.getByRole("button",{name:/Принять · Согласие на рекламные/})).toBeVisible();
  for(const kind of ["terms","privacy","consent","offer","cookies","dpa"]){
    const doc=await page.request.get("/legal/"+kind);
    expect(doc.status()).toBe(200);expect(await doc.text()).toContain("synthetic-v1");
  }

});
