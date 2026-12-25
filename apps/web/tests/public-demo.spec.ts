import {expect, test} from "@playwright/test";

const sections = ["overview", "agents", "catalog", "conversations", "analytics"];

for (const width of [320, 1440]) {
  for (const colorScheme of ["light", "dark"] as const) {
    test(`public demo without a session · ${width} · ${colorScheme}`, async ({page, context}) => {
      await page.setViewportSize({width, height: 900});
      await page.emulateMedia({colorScheme});
      const unexpected: string[] = [];
      const errors: string[] = [];
      page.on("pageerror", error => errors.push(error.message));
      page.on("request", request => {
        const path = new URL(request.url()).pathname;
        if (request.method() !== "GET" || path.startsWith("/api/") || path.startsWith("/dashboard")) {
          unexpected.push(request.method() + " " + path);
        }
      });
      expect(await context.cookies()).toEqual([]);
      await page.goto("/");
      await page.getByRole("link", {name: "Посмотреть демо", exact: true}).click();
      await expect(page).toHaveURL(/\/demo$/);
      for (const section of sections) {
        const path = section === "overview" ? "/demo" : "/demo/" + section;
        const nav = page.getByRole("navigation", {name: "Разделы демо"});
        await nav.locator(`a[href="${path}"]`).click();
        await expect(page).toHaveURL(new RegExp(path + "$"));
        await page.reload();
        await expect(page.getByText("Демонстрационный режим", {exact: true})).toBeVisible();
        await expect(page.getByRole("link", {name: "Создать свой кабинет"})).toHaveAttribute("href", "/register");
        await expect(page.locator("main form, main [contenteditable], main a[href^='/dashboard']")).toHaveCount(0);
        await page.evaluate(() => document.fonts.ready);
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
        if (section === "agents") {
          await expect(page.getByRole("tab")).toHaveCount(7);
          await page.getByRole("tab").first().press("End");
          await expect(page.getByRole("tab").last()).toHaveAttribute("aria-selected", "true");
        } else if (section === "catalog") {
          await expect(page.getByText("Наушники Air One")).toBeVisible();
        } else if (section === "conversations") {
          await page.locator("main summary").first().click();
          await expect(page.getByText(/Цена — 7 990/)).toBeVisible();
        } else {
          await page.getByRole("button", {name: /Заказы/}).click();
          await expect(page.getByRole("slider")).toHaveAttribute("aria-valuetext", /Вс · 6/);
        }
      }
      expect(await context.cookies()).toEqual([]);
      expect(unexpected).toEqual([]);
      expect(errors).toEqual([]);
    });
  }
}

test("direct links keep private pages and APIs protected", async ({page, request}) => {
  const org = "00000000-0000-4000-8000-000000000031";
  await page.goto("/demo/catalog?org=" + org);
  await expect(page.getByText("Наушники Air One")).toBeVisible();
  await expect(page.locator("main")).not.toContainText(org);
  expect((await request.get("/demo/unknown")).status()).toBe(404);
  for (const path of ["/dashboard", "/dashboard/demo?org=" + org, "/dashboard/products?org=" + org]) {
    await page.goto(path);
    await expect(page).toHaveURL(/\/login$/);
  }
  for (const path of ["/api/v1/auth/me", "/api/v1/organizations", "/api/v1/organizations/" + org + "/products"]) {
    expect((await request.get(path)).status()).toBe(401);
  }
});
