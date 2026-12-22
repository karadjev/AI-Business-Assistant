import {expect, test} from "@playwright/test";
import {execFileSync} from "node:child_process";

type User = {email:string; password:string};
const widths = [360,390,768,1024,1280,1440,1920];

test("публичная главная показывает синтетический кабинет без запросов к приватному API", async ({page})=>{
  const paths:string[] = [];
  page.on("request",request=>paths.push(new URL(request.url()).pathname));
  await page.goto("/");
  await expect(page.getByRole("heading",{level:1})).toHaveText("ИИ-ассистенты для роста вашего бизнеса");
  await expect(page.getByText("Демо · синтетические данные",{exact:true})).toBeVisible();
  await expect(page.getByRole("main").getByRole("link",{name:"Посмотреть демо",exact:true})).toHaveAttribute("href","/dashboard/demo");
  await expect(page.locator("#capabilities").getByRole("link")).toHaveCount(4);
  await expect(page.locator("#channels").getByText("Тестовый режим",{exact:true})).toHaveCount(3);
  for (const width of widths) {
    await page.setViewportSize({width,height:900});
    expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  }
  expect(paths.filter(path=>path.startsWith("/api/") || path.startsWith("/dashboard") || path.includes("approved-home-art"))).toEqual([]);
});

test("мобильная навигация открывает доступные разделы и сохраняет контекст организации",async ({browser})=>{
  test.setTimeout(45000);
  const bin=process.env.ABA_BROWSER_FIXTURE_BIN;
  test.skip(!bin,"Требуется синтетическая организация");
  const fixture=JSON.parse(execFileSync(bin!,["seed"],{encoding:"utf8"})) as {shops:{id:string;owner:User}[];member:User};
  const shop=fixture.shops[0];
  const baseURL=process.env.SMOKE_WEB_URL??"http://127.0.0.1:3000";
  const owner=await browser.newContext({baseURL,viewport:{width:390,height:844},colorScheme:"dark"});
  const member=await browser.newContext({baseURL,viewport:{width:360,height:800},colorScheme:"light"});
  async function signIn(context:typeof owner,user:User) {
    const page=await context.newPage();
    await page.goto("/login?method=password");
    await page.getByLabel("Email",{exact:true}).fill(user.email);
    await page.getByLabel("Пароль",{exact:true}).fill(user.password);
    await page.getByRole("button",{name:"Войти",exact:true}).click();
    await page.waitForURL(/\/dashboard$/);
    await page.goto(`/dashboard?org=${shop.id}`);
    return page;
  }
  try {
    const page=await signIn(owner,shop.owner);
    const nav=page.getByRole("navigation",{name:"Нижняя навигация"});
    await expect(page.getByRole("heading",{name:"Добро пожаловать!"})).toBeVisible();
    expect(await nav.getByRole("link").allTextContents()).toEqual(["Главная","Диалоги","Каталог","Аналитика","Настройки"]);
    await nav.getByRole("link",{name:"Аналитика",exact:true}).click();
    await expect(page).toHaveURL(/view=analytics#activity$/);
    await expect(nav.getByRole("link",{name:"Аналитика",exact:true})).toHaveAttribute("aria-current","page");
    await expect(page.locator("#activity")).toBeInViewport();
    await nav.getByRole("link",{name:"Каталог",exact:true}).click();
    await expect(page).toHaveURL(new RegExp(`/dashboard/products\\?org=${shop.id}$`));
    await expect(nav.getByRole("link",{name:"Каталог",exact:true})).toHaveAttribute("aria-current","page");
    await page.locator(".secondary-nav > summary").click();
    const menu=page.getByRole("navigation",{name:"Дополнительные разделы"});
    await expect(menu.getByRole("link",{name:"Интеграции",exact:true})).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(menu).toBeHidden();
    await nav.getByRole("link",{name:"Настройки",exact:true}).click();
    const field=page.getByLabel("Название организации",{exact:true});
    await field.focus();
    await expect(field).toBeInViewport();
    await page.evaluate(()=>{
      if (!window.visualViewport) throw Error("VisualViewport недоступен");
      Object.defineProperty(window.visualViewport,"height",{configurable:true,value:window.innerHeight-260});
      window.visualViewport.dispatchEvent(new Event("resize"));
    });
    await expect(nav).toBeHidden();
    await page.evaluate(()=>{
      if (!window.visualViewport) return;
      Reflect.deleteProperty(window.visualViewport,"height");
      window.visualViewport.dispatchEvent(new Event("resize"));
    });
    await expect(nav).toBeVisible();
    await nav.getByRole("link",{name:"Главная",exact:true}).click();
    for (const width of widths) {
      await page.setViewportSize({width,height:844});
      expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    }
    const limited=await signIn(member,fixture.member);
    const limitedNav=limited.getByRole("navigation",{name:"Нижняя навигация"});
    await expect(limitedNav.getByRole("link",{name:"Настройки",exact:true})).toHaveCount(0);
    await expect(limitedNav.getByRole("link",{name:"Диалоги",exact:true})).toHaveCount(0);
  } finally {await Promise.all([owner.close(),member.close()]);}
});
