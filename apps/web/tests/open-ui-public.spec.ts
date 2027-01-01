import {test,expect} from "@playwright/test";

test("agent showcase: seven identities, stable content, keyboard and reduced motion",async({page})=>{
  const paths:string[]=[];
  page.on("request",request=>paths.push(new URL(request.url()).pathname));
  await page.emulateMedia({reducedMotion:"reduce",colorScheme:"dark"});
  await page.goto("/");
  const tabs=page.getByRole("tablist",{name:"Специализации AI-агентов"}).getByRole("tab");
  const panel=page.getByRole("tabpanel");
  await expect(tabs).toHaveCount(7);
  await expect(tabs.first()).toHaveAttribute("aria-selected","true");
  await tabs.nth(1).click();
  await expect(panel.getByRole("heading",{name:"Продажи"})).toBeVisible();
  await tabs.nth(1).press("End");
  await expect(tabs.last()).toBeFocused();
  await expect(panel.getByRole("heading",{name:"Аналитика"})).toBeVisible();
  await tabs.last().press("Home");
  await expect(tabs.first()).toBeFocused();
  await expect(panel.getByRole("heading",{name:"Поддержка"})).toBeVisible();
  await expect(panel.locator(".openui-agent-detail-content")).toHaveCSS("animation-name","none");
  for (const width of [360,390,768,1024,1440,1920]) {
    await page.setViewportSize({width,height:900});
    expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  }
  expect(paths.filter(path=>path.startsWith("/api/")||path.startsWith("/dashboard"))).toEqual([]);
});

test("features reuse the same selector",async({page})=>{
  await page.goto("/features");
  await page.getByRole("tab",{name:"Финансы",exact:true}).click();
  await expect(page.getByRole("tabpanel").getByRole("heading",{name:"Финансы"})).toBeVisible();
});

test("public pricing: selection, native controls, saved draft, responsive summary",async({page})=>{
  test.skip(process.env.ABA_OPENUI_PRICING_FIXTURE!=="1","Run only with the isolated subscription-plans fixture");
  await page.goto("/pricing");
  const total=page.getByRole("region",{name:"Итог подписки"}).getByRole("status");
  const boxes=page.getByRole("group",{name:"AI-агенты"}).getByRole("checkbox");
  await expect(boxes).toHaveCount(7);
  for (let index=0;index<3;index++) await boxes.nth(index).check();
  await expect(total).toContainText(/8\s970/);
  await page.getByRole("radio",{name:/Полный бизнес/}).check();
  await expect(total).toContainText(/18\s000/);
  await expect(boxes.first()).toBeDisabled();
  await page.reload();
  await expect(page.getByRole("radio",{name:/Полный бизнес/})).toBeChecked();
  await page.getByRole("radio",{name:/Индивидуальная/}).check();
  await expect(total).toContainText(/8\s970/);
  for (const width of [360,390,768,1024,1440]) {
    await page.setViewportSize({width,height:900});
    expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  }
  await expect(page.getByText(process.env.ABA_PUBLIC_REVIEW_MODE === "true" ?
    "Эта страница открыта для проверки тарифов. Регистрация, личный кабинет и онлайн-оплата закрыты." :
    /Онлайн-оплата пока недоступна/)).toBeVisible();
});

test("mobile price summary leaves the first choice accessible",async({page})=>{
  test.skip(process.env.ABA_OPENUI_PRICING_FIXTURE!=="1","Use isolated plans only");
  await page.setViewportSize({width:390,height:844});
  await page.goto("/pricing");
  const boxes=page.getByRole("checkbox");
  await boxes.first().check();
  await page.locator(".subscription-agent-options").evaluate(node=>node.scrollIntoView({block:"start"}));
  const bar=page.locator(".business-mobile-summary");
  await expect(bar).toContainText(/2\s990/);
  const first=await boxes.first().boundingBox();
  expect(first!.y+first!.height).toBeLessThan((await bar.boundingBox())!.y);
  await bar.getByRole("link").click();
  await expect(page.locator("#subscription-summary")).toBeInViewport();
  await expect(page.locator("#subscription-summary")).toContainText(/2\s990/);
});
