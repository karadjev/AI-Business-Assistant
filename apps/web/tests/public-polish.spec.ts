import {expect, test} from "@playwright/test";

const publicPages = [
  ["/","Главная",/Весь бизнес в одном окне/], ["/features","Возможности",/^Возможности$/],
  ["/solutions","Решения",/^Решения$/], ["/pricing","Тарифы",/^Тарифы$/],
  ["/resources","Ресурсы",/^Ресурсы$/],
] as const;

test("публичная навигация, прямые URL, история и CTA", async ({page,request})=>{
  const errors:string[] = [];
  page.on("pageerror",error=>errors.push(error.message));
  await page.goto("/");
  const nav = page.getByRole("navigation",{name:"Основная навигация"});
  for(const [path,name,heading] of publicPages) {
    await nav.getByRole("link",{name,exact:true}).click();
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    await expect(page.getByRole("heading",{level:1,name:heading})).toBeVisible();
    await expect(nav.getByRole("link",{name,exact:true})).toHaveAttribute("aria-current","page");
    await expect.poll(()=>page.locator("link[rel=canonical]").evaluate((link:HTMLLinkElement)=>link.href))
      .toBe(new URL(path,"https://ai-business-store.com").href);
    expect((await request.get(path,{maxRedirects:0})).status()).toBe(200);
  }
  await page.goBack();
  await expect(page).toHaveURL(/\/pricing$/);
  await page.goForward();
  await expect(page).toHaveURL(/\/resources$/);
  await page.getByText("Когда сотрудник должен подтвердить действие AI?",{exact:true}).click();
  await expect(page.getByText(/Поручения с согласованием поступают/)).toBeVisible();
  await page.getByRole("link",{name:"Состояние системы",exact:true}).first().click();
  await expect(page).toHaveURL(/\/status$/);
  await nav.getByRole("link",{name:"Тарифы",exact:true}).click();
  await expect(page.getByRole("heading",{level:1,name:"Тарифы",exact:true})).toBeVisible();
  await expect(page.getByRole("radio")).toHaveCount(2);
  for(const plan of ["Полный бизнес","Индивидуальная подписка"]) {
    await page.getByRole("radio",{name:new RegExp(plan)}).check();
    await page.getByRole("link",{name:"Продолжить в кабинете",exact:true}).click();
    await expect(page).toHaveURL(/\/login/);
    await page.goBack();
    await expect(page).toHaveURL(/\/pricing$/);
  }
  await page.goto("/");
  await page.getByRole("link",{name:"Как получить доступ",exact:true}).click();
  await expect(page).toHaveURL(/\/resources#demo$/);
  await page.goto("/");
  await expect(page.getByRole("link",{name:"Зарегистрироваться",exact:true})).toHaveCount(1);
  await expect(page.locator("#channels").getByRole("link")).toHaveAttribute("href","/resources#integrations");
  await page.getByRole("link",{name:"Посмотреть демо",exact:true}).click();
  await expect(page).toHaveURL(/\/demo$/);
  await expect(page.getByText("Демонстрационный режим",{exact:true})).toBeVisible();
  expect((await request.get("/login")).headers()["x-robots-tag"]).toBe("noindex, nofollow");
  expect(await (await request.get("/sitemap.xml")).text()).toContain("https://ai-business-store.com/pricing");
  expect(await (await request.get("/robots.txt")).text()).toContain("Disallow: /dashboard");
  expect(errors).toEqual([]);
});

test("мобильное меню, системная тема и сохранение выбора", async ({page})=>{
  await page.setViewportSize({width:360,height:800});
  await page.emulateMedia({colorScheme:"dark",reducedMotion:"reduce"});
  await page.goto("/");
  const theme = page.getByRole("button",{name:/^Тема:/});
  const background = ()=>page.locator("body").evaluate(node=>getComputedStyle(node).backgroundColor);
  const dark = await background();
  await page.emulateMedia({colorScheme:"light"});
  await expect.poll(background).not.toBe(dark);
  await theme.click();
  await theme.click();
  await expect.poll(background).toBe(dark);
  await page.reload();
  await expect.poll(background).toBe(dark);
  const menu = page.locator(".public-nav-mobile summary");
  await menu.click();
  await page.keyboard.press("Escape");
  await expect(menu).toBeFocused();
  await menu.click();
  await page.getByRole("navigation",{name:"Основная навигация"}).getByRole("link",{name:"Возможности"}).click();
  await expect(page).toHaveURL(/\/features$/);
  await expect(page.locator(".public-nav-mobile")).not.toHaveAttribute("open","");
  await expect(page.locator("html")).toHaveAttribute("data-theme","dark");
  const featuresDark = await background();
  await theme.click();
  await expect(theme).toHaveAccessibleName(/как в системе/);
  await expect.poll(background).not.toBe(featuresDark);
  await theme.click();
  await expect(page.locator("html")).toHaveAttribute("data-theme","light");
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("data-theme","light");
  for(const width of [360,390,768,1024,1280,1440,1920]) {
    await page.setViewportSize({width,height:900});
    for(const [path] of publicPages) {
      await page.goto(path);
      expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    }
  }
});
