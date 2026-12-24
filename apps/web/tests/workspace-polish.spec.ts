import {execFileSync} from "node:child_process";
import {randomUUID} from "node:crypto";
import {expect, test} from "@playwright/test";

test("мобильный кабинет объясняет пустые состояния и настройку тестовых каналов", async ({page})=>{
  const fixture = process.env.ABA_BROWSER_FIXTURE_BIN;
  test.skip(!fixture, "Нужен изолированный синтетический стенд");
  const {org,owner} = JSON.parse(execFileSync(fixture!,["demo",randomUUID()],{encoding:"utf8"}));
  await page.setViewportSize({width:390,height:844});
  await page.goto("/login?method=password");
  await page.getByLabel("Email",{exact:true}).fill(owner.email);
  await page.getByLabel("Пароль",{exact:true}).fill(owner.password);
  await page.getByRole("button",{name:"Войти",exact:true}).click();
  await expect(page).toHaveURL(/\/dashboard$/);
  await page.goto(`/dashboard/workshop?org=${org}`);
  await expect(page.getByRole("heading",{name:"Рабочая организация недоступна"})).toBeVisible();
  await expect(page.getByRole("link",{name:"Мои организации"})).toHaveAttribute("href","/dashboard/organizations");
  await expect(page.getByRole("button",{name:"Быстрый переход"})).toBeVisible();

  await page.goto(`/dashboard/integrations/telegram?org=${org}`);
  await expect(page.getByRole("heading",{name:"Тестовый бот ещё не подключён"})).toBeVisible();
  await expect(page.getByLabel(/Данные подключения/)).toBeVisible();
  await expect(page.getByRole("main")).not.toContainText(/ciphertext|exactly-once|mock transport/i);

  await page.goto(`/dashboard/settings?org=${org}`);
  await page.getByRole("button",{name:/Принять · Поручение/}).click();
  await expect(page.getByText("Действие зарегистрировано.")).toBeVisible();
  await page.goto(`/dashboard/integrations/whatsapp?org=${org}`);
  await expect(page.getByRole("heading",{name:"Настройка WhatsApp"})).toBeVisible();
  await page.getByLabel("Идентификатор номера телефона").fill(String(parseInt(org.replaceAll("-","").slice(-10),16)));
  await page.getByRole("button",{name:"Сохранить тестовую настройку",exact:true}).click();
  await expect(page.getByText("Тестовый канал настроен", {exact:true})).toBeVisible();
  await page.getByRole("button",{name:"Включить тестовую отправку",exact:true}).click();
  await expect(page.getByRole("button",{name:"Остановить тестовую отправку",exact:true})).toBeVisible();
  await page.getByText("Бюджет, шаблоны и проверка подключения",{exact:true}).click();
  await expect(page.getByRole("heading",{name:"Бюджет WhatsApp",exact:true})).toBeVisible();

  await page.goto(`/dashboard/integrations/instagram?org=${org}`);
  await expect(page.getByText(/Реальные сообщения не принимаются/)).toBeVisible();
  expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
});
