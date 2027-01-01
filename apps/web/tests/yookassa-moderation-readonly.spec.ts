import {expect, test} from "@playwright/test";

test("ЮKassa review mode exposes prices and legal links without registration or checkout links", async ({page}) => {
  test.skip(process.env.ABA_PUBLIC_REVIEW_MODE !== "true", "Requires the isolated public review mode");
  await page.goto("/");
  await expect(page.getByRole("status").getByText("Регистрация и оплата закрыты")).toBeVisible();
  for (const href of ["/register", "/login", "/dashboard", "/resources", "/features", "/solutions"]) {
    await expect(page.locator(`a[href^="${href}"]`)).toHaveCount(0);
  }
  await expect(page.getByRole("link", {name: "Посмотреть тарифы"})).toHaveAttribute("href", "/pricing");
  await page.goto("/pricing");
  await expect(page.getByRole("group", {name: "AI-агенты"}).getByRole("checkbox")).toHaveCount(7);
  await expect(page.getByText("Регистрация, личный кабинет и онлайн-оплата закрыты.")).toBeVisible();
  await expect(page.locator('a[href^="/dashboard"]')).toHaveCount(0);
  await expect(page.locator('a[href^="/register"]')).toHaveCount(0);
  for (const path of ["/legal/offer", "/legal/terms", "/legal/requisites"]) {
    await expect(page.locator(`a[href="${path}"]`).first()).toBeVisible();
  }
});
