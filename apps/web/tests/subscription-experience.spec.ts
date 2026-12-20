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
  await page.screenshot({path:testInfo.outputPath("pricing-desktop.png"),fullPage:true,animations:"disabled"});
  await page.evaluate(()=>localStorage.setItem("aba-theme","light"));
  await page.setViewportSize({width:390,height:844});
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("data-theme","light");
  await expect(total).toContainText(/18\s000/);
  expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await page.screenshot({path:testInfo.outputPath("pricing-mobile.png"),fullPage:true,animations:"disabled"});
  await page.getByRole("main").getByRole("link",{name:"Зарегистрироваться"}).click();
  await expect(page).toHaveURL(/\/register$/);
  await page.goto("/login");
  await page.getByLabel("Email",{exact:true}).fill(fixture.owner.email);
  await page.getByLabel("Пароль",{exact:true}).fill(fixture.owner.password);
  await page.getByRole("button",{name:"Войти",exact:true}).click();
  await page.getByRole("link",{name:"Продолжить выбор подписки"}).click();
  await expect(page.getByRole("radio",{name:/Полный бизнес/})).toBeChecked();
  const review = page.getByRole("button",{name:"Проверить и оформить тестовый счёт"});
  await page.getByRole("radio",{name:/Индивидуальная/}).check();
  for(const box of await page.getByRole("group",{name:"AI-агенты"}).getByRole("checkbox").all()) await box.uncheck();
  await expect(review).toBeDisabled();
  await page.getByRole("radio",{name:/Полный бизнес/}).check();
  await review.click();
  await page.getByRole("button",{name:"Отменить оформление"}).click();
  await expect(page.getByText("Оформление отменено. Счёт не создан.")).toBeVisible();
  const billingPath = `/api/v1/organizations/${fixture.org}/agent-billing`;
  expect((await (await page.request.get(billingPath)).json()).invoices).toHaveLength(0);

  await review.click();
  await page.getByRole("button",{name:"Создать тестовый счёт"}).click();
  await expect(page.getByText(/Ожидает тестового платежа/)).toBeVisible();
  const {invoices:[invoice]} = await (await page.request.get(billingPath)).json();
  expect(invoice).toMatchObject({amount:1800000,status:"pending"});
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
});
