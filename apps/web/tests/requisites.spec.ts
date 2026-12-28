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
      await expect(page.getByText(/Черновик для юридической проверки/)).toBeVisible();
      await page.goBack();
    }
  });
}
