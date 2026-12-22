import {test, expect, type Browser} from "@playwright/test";
import {execFileSync} from "node:child_process";
import {randomUUID} from "node:crypto";

type Account = {email: string; password: string};
async function login(browser: Browser, user: Account) {
  const page = await browser.newPage({baseURL: process.env.SMOKE_WEB_URL});
  await page.goto("/login?method=password");
  await page.getByLabel("Email", {exact: true}).fill(user.email);
  await page.getByLabel("Пароль", {exact: true}).fill(user.password);
  await page.getByRole("button", {name: "Войти", exact: true}).click();
  await expect(page).toHaveURL(/\/dashboard$/);
  return page;
}

test("synthetic installment preview, explicit consent, staff access and deletion", async ({browser}) => {
  const bin = process.env.ABA_BROWSER_FIXTURE_BIN;
  if (!bin) throw new Error("isolated fixture required");
  const fixture = JSON.parse(execFileSync(bin, ["demo", randomUUID(), "installment"], {encoding: "utf8"})) as
    {org: string; owner: Account; staff: Account; member: Account};
  const page = await login(browser, fixture.owner);
  const staff = await login(browser, fixture.staff);
  const member = await login(browser, fixture.member);
  const path = `/dashboard/installment-demo?org=${fixture.org}`;
  await page.goto(path);
  await page.getByLabel("Тестовый вопрос").selectOption({label: "Как передать тестовое обращение?"});
  await page.getByRole("button", {name: "Задать вопрос от имени тестового клиента"}).click();
  await expect(page.getByRole("region", {name: "Ответ агента и согласие"})).toContainText("[SYNTHETIC · MOCK]");
  await expect(page.getByRole("button", {name: "Передать обращение", exact: true})).toBeDisabled();
  await staff.goto(path);
  await expect(staff.getByText("Подтверждённых обращений пока нет.")).toBeVisible();
  await page.getByRole("checkbox").check();
  await page.getByRole("button", {name: "Передать обращение", exact: true}).click();
  await expect(page.getByRole("status")).toContainText("передано сотруднику");
  await staff.reload();
  await staff.getByRole("link", {name: "Открыть диалог сотрудника"}).click();
  await expect(staff.getByText("Согласен передать синтетическое обращение сотруднику.", {exact: true})).toBeVisible();
  await member.goto(path);
  await expect(member.getByText("Выберите тестовую организацию с доступом к обращениям.")).toBeVisible();
  await page.getByRole("button", {name: "Удалить обращение", exact: true}).click();
  await expect(page.getByText("Подтверждённых обращений пока нет.")).toBeVisible();
  await staff.close();
  await page.close();
  await member.close();
});
