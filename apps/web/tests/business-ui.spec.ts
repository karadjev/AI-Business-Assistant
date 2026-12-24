import {test,expect} from "@playwright/test";
const org="00000000-0000-4000-8000-000000000031";
const widths=[360,390,768,1024,1440,1920];

test("business home: entrepreneur-oriented entry points, mobile menu and themes",async({page})=>{
  await page.emulateMedia({colorScheme:"light",reducedMotion:"reduce"});
  await page.goto("/");
  await expect(page.getByRole("main").getByRole("link",{name:"Создать кабинет",exact:true})).toHaveAttribute("href","/register");
  await expect(page.getByRole("main").getByRole("link",{name:"Посмотреть демо",exact:true})).toHaveAttribute("href","/dashboard/demo");
  await page.setViewportSize({width:390,height:844});
  await page.locator(".public-nav-mobile summary").click();
  await expect(page.locator(".public-nav-mobile nav").getByRole("link",{name:"Тарифы"})).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.locator(".public-nav-mobile nav")).toBeHidden();
  const theme=page.getByRole("button",{name:/^Тема:/});
  await theme.click();await expect(page.locator("html")).toHaveAttribute("data-theme","light");
  await theme.click();await expect(page.locator("html")).toHaveAttribute("data-theme","dark");
  for(const width of widths) {
    await page.setViewportSize({width,height:900});
    expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  }
  await page.reload();await expect(page.locator("html")).toHaveAttribute("data-theme","dark");
});

test("workspace design: only isolated read-only synthetic preview",async({page,context,baseURL})=>{
  test.skip(process.env.ABA_BUSINESS_UI_FIXTURE!=="1","Run only with the read-only design fixture");
  await page.goto("/dashboard");
  await expect(page).toHaveURL(/\/login$/);
  await context.addCookies([{name:"aba_session",value:"aba031-design-only",url:baseURL!,httpOnly:true,sameSite:"Lax"}]);
  await page.goto("/dashboard?org="+org);
  await expect(page.getByRole("heading",{name:"Север · электроника (демо)",exact:true})).toBeVisible();
  await expect(page.getByRole("heading",{name:"Требуют внимания",exact:true})).toBeVisible();
  await expect(page.getByRole("region",{name:"Показатели организации"})).toContainText("42");
  await expect(page.getByRole("navigation",{name:"Нижняя навигация"})).toBeHidden();
  await page.setViewportSize({width:1440,height:940});
  const attention=await page.locator(".priority-panel").boundingBox();
  const trend=await page.locator(".overview-trend").boundingBox();
  const history=await page.locator(".overview-tasks").boundingBox();
  expect(attention!.y).toBeLessThan(history!.y);
  expect(Math.abs(attention!.y-trend!.y)).toBeLessThan(3);
  await page.keyboard.press("Control+k");
  const dialog=page.getByRole("dialog",{name:"Быстрый переход"});
  await expect(dialog).toBeVisible();
  await dialog.getByRole("textbox").fill("Товары");
  await expect(dialog.getByRole("link",{name:"Товары",exact:true})).toHaveAttribute("href","/dashboard/products?org="+org);
  await page.keyboard.press("Escape");await expect(dialog).toBeHidden();
  for(const width of widths) {
    await page.setViewportSize({width,height:900});
    expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  }
  await page.setViewportSize({width:390,height:844});
  const nav=page.getByRole("navigation",{name:"Нижняя навигация"});
  await expect(nav.getByRole("link",{name:"Главная",exact:true})).toHaveAttribute("aria-current","page");
  await nav.getByRole("link",{name:"Каталог",exact:true}).click();
  await expect(page).toHaveURL(/\/dashboard\/products\?org=/);
  await expect(page.getByRole("heading",{name:"Товары",exact:true})).toBeVisible();
  await expect(page.getByText("Наушники Air One",{exact:true}).last()).toBeVisible();
  await expect(nav.getByRole("link",{name:"Каталог",exact:true})).toHaveAttribute("aria-current","page");
  await page.locator(".secondary-nav > summary").click();
  await expect(page.getByRole("navigation",{name:"Дополнительные разделы"}).getByRole("link",{name:"Интеграции",exact:true})).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("navigation",{name:"Дополнительные разделы"})).toBeHidden();
  await nav.getByRole("link",{name:"Главная",exact:true}).click();
  await page.setViewportSize({width:1440,height:1000});
  await expect(page.getByRole("heading",{name:"Требуют внимания",exact:true})).toBeVisible();
});

test("weekly overview: keyboard, touch-sized viewport and order disclosure",async({page})=>{
  await page.setViewportSize({width:360,height:800});
  await page.goto("/");
  const sample=page.locator(".aba-sample");
  const chart=sample.getByRole("slider");
  const orders=sample.getByRole("button",{name:/Заказы/});
  await orders.click();
  await expect(orders).toHaveAttribute("aria-pressed","true");
  await chart.press("Home");
  await expect(chart).toHaveAttribute("aria-valuetext","Пн · 3");
  await chart.press("ArrowRight");
  await expect(sample.locator(".aba-chart-value")).toHaveText("Вт · 7");
  await sample.getByRole("button",{name:/Обращения/}).click();
  await expect(chart).toHaveAttribute("aria-valuetext","Вс · 25");
  await sample.locator("summary").click();
  await expect(sample.getByText(/Беспроводные наушники/)).toBeVisible();
  expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
});
