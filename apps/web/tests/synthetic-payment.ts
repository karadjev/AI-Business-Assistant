import {createHmac, randomUUID} from "node:crypto";
import {expect, type APIRequestContext} from "@playwright/test";

export async function payTestInvoice(request: APIRequestContext, org: string, invoice: {id:string; amount:number}) {
  const localOrigin = /^http:\/\/127\.0\.0\.1:[1-9]\d{0,4}$/;
  const web = process.env.SMOKE_WEB_URL ?? "";
  const api = process.env.ABA_TEST_PAYMENT_API ?? "";
  const key = process.env.ABA_TEST_PAYMENT_KEY_HEX ?? "";
  if (!localOrigin.test(web) || !localOrigin.test(api) || !/^[a-f0-9]{64}$/i.test(key)) {
    throw new Error("An isolated loopback web and test payment simulator are required");
  }
  const payload = JSON.stringify({event_id:randomUUID(), organization_id:org, invoice_id:invoice.id,
    kind:"capture", currency:"RUB", amount_kopecks:invoice.amount});
  const signature = createHmac("sha256", Buffer.from(key,"hex")).update(payload).digest("hex");
  const paid = await request.post(api+"/api/v1/webhooks/test-agent-payments", {
    headers:{"Content-Type":"application/json","X-ABA-Payment-Signature":signature}, data:payload, maxRedirects:0,
  });
  expect(paid.ok(), "synthetic payment accepted").toBe(true);
  expect(await paid.json()).toEqual({applied:true});
}
