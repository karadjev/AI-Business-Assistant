import {createHmac} from "node:crypto";
import {expect, type Page} from "@playwright/test";

function totp(secret: string) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  const bits = Array.from(secret, c => alphabet.indexOf(c).toString(2).padStart(5, "0")).join("");
  const key = Buffer.from((bits.match(/.{8}/g) ?? []).map(b => parseInt(b, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000)));
  const hash = createHmac("sha1", key).update(counter).digest();
  return String((hash.readUInt32BE(hash[19] & 15) & 0x7fffffff) % 1000000).padStart(6, "0");
}

export async function enrollBrowserOwner(page: Page, email: string, password: string) {
  const origin = process.env.SMOKE_WEB_URL!;
  if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(origin) || !email.endsWith(".test")) throw Error("isolated browser fixture required");
  const csrf = (await page.context().cookies()).find(c => c.name === "aba_csrf")?.value;
  const headers = {Origin: origin, "X-CSRF-Token": csrf ?? ""};
  const enroll = (code: string) => page.request.post("/api/v1/auth/mfa", {headers, data: {code}});
  const setup = await enroll("");
  expect(setup.status()).toBe(200);
  const confirmation = await enroll(totp((await setup.json()).key));
  expect(confirmation.status()).toBe(200);
  const {recovery_codes} = await confirmation.json();
  expect(recovery_codes).toHaveLength(10);
  const login = await page.request.post("/api/v1/auth/login", {
    headers: {Origin: origin}, data: {email, password, factor: recovery_codes[0]},
  });
  expect(login.status()).toBe(200);
  await page.goto("/dashboard");
}
