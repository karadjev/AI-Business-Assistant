import {expect, test} from "@playwright/test";

for (const theme of ["light", "dark"]) {
  test("public requisites and legal links in " + theme, async ({page}) => {
    await page.setViewportSize(theme === "dark" ? {width: 360, height: 800} : {width: 1440, height: 900});
    await page.addInitScript(value => localStorage.setItem("aba-theme", value), theme);
    await page.goto("/pricing");
    await page.getByRole("contentinfo").getByRole("link", {name: "Реквизиты"}).click();
    await expect(page).toHaveURL(/\/legal\/requisites$/);
    await expect(page.getByRole("heading", {name: "Реквизиты"})).toBeVisible();
    await expect(page.getByText("Реквизиты продавца пока не опубликованы.")).toBeVisible();
    await expect(page.locator("dl")).toHaveCount(0);
    await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    for (const kind of ["terms", "offer"]) {
      await page.locator('main a[href="/legal/' + kind + '"]').click();
      await expect(page.getByText(process.env.ABA_PUBLIC_REVIEW_MODE === "true" ?
        /synthetic-review-v1/ : /Черновик для юридической проверки/)).toBeVisible();
      await page.goBack();
    }
  });
}

test("public pricing explains digital delivery and links to seller documents without signing in", async ({page}) => {
  await page.goto("/pricing");
  const service = page.getByRole("region", {name: "Как предоставляется услуга"});
  await expect(service).toBeVisible();
  await expect(service).toContainText("доступ предоставляется в личном кабинете");
  await expect(service).toContainText("оплата не принимается");
  for (const [label, href] of [
    ["Пользовательское соглашение", "/legal/terms"],
    ["Оферта, условия оказания услуг и возврата средств", "/legal/offer"],
    ["Контакты и реквизиты продавца", "/legal/requisites"],
  ]) {
    await expect(service.getByRole("link", {name: label})).toHaveAttribute("href", href);
  }
  await service.getByRole("link", {name: "Контакты и реквизиты продавца"}).click();
  await expect(page).toHaveURL(/\/legal\/requisites$/);
  await expect(page.getByRole("heading", {name: "Реквизиты"})).toBeVisible();
});
