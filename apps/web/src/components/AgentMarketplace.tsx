"use client";

import {useRef,useState,type FormEvent} from "react";
import {csrf} from "./IdentityForm";

type Product = {agent_id:string;code:string;monthly_price_kopecks:number};
export type Marketplace = {currency:string;products:Product[];full_business?:{code:string;monthly_price_kopecks:number}};
type Invoice = {
  id:string; amount:number; refunded:number; status:"pending"|"paid"|"partially_refunded"|"refunded";
  created_at:string; lines:{product_code:string; ends_at:string|null}[];
};
type Billing = {test_checkout:boolean; access_model:"full_business"|"individual"|"legacy"|"synthetic"|"unavailable"; auto_renew:boolean; active_products:string[]; invoices:Invoice[]};
const invoiceStatus = {
  pending:"Ожидает тестового платежа", paid:"Оплачен", partially_refunded:"Частичный возврат", refunded:"Возвращён",
};
const names:Record<string,string> = {
  CUSTOMER_SUPPORT:"Поддержка клиентов",
  FULL_BUSINESS:"Полный бизнес",
  SALES:"Продажи",
  INVENTORY:"Товары и остатки",
  MARKETING:"Маркетинг",
  FINANCE:"Финансы",
  ANALYTICS:"Аналитика",
  BUSINESS_MANAGER:"Управление бизнесом",
};

export function AgentMarketplace({org,marketplace,billing}:{org:string;marketplace:Marketplace;billing:Billing|null}) {
  const [history,setHistory] = useState(billing);
  const retry = useRef<{selection:string;key:string}|null>(null);
  const [fullBusiness,setFullBusiness] = useState(false);
  const [total,setTotal] = useState<number|null>(null);
  const [error,setError] = useState("");
  const [busy,setBusy] = useState(false);
  const money = new Intl.NumberFormat("ru-RU",{style:"currency",currency:marketplace.currency,maximumFractionDigits:2});
  async function billingRequest(command?:Record<string,unknown>) {
    setBusy(true);
    setError("");
    try {
      const response = await fetch(`/api/v1/organizations/${org}/agent-billing`,{
        method:command?"POST":"GET",
        headers:command?{"Content-Type":"application/json","X-CSRF-Token":csrf()}:undefined,
        body:command?JSON.stringify(command):undefined,
        signal:AbortSignal.timeout(8000),
      });
      const result = await response.json();
      if (!response.ok) throw new Error(result.error?.message??"Счета временно недоступны.");
      if (command?.action==="invoice") {
        retry.current = null;
        setHistory(current=>({...result,invoices:[
          ...result.invoices,...(current?.invoices??[]).filter(invoice=>!result.invoices.some((created:Invoice)=>created.id===invoice.id)),
        ]}));
      } else {
        setHistory(result);
      }
    } catch (reason) {
      setError(reason instanceof Error?reason.message:"Счета временно недоступны.");
    } finally {
      setBusy(false);
    }
  }

  async function quote(event:FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const product_codes = fullBusiness && marketplace.full_business
      ? [marketplace.full_business.code]
      : new FormData(event.currentTarget).getAll("agent").map(String);
    if ((event.nativeEvent as SubmitEvent).submitter?.getAttribute("value")==="invoice") {
      if (!product_codes.length) {
        setError("Выберите хотя бы одного агента.");
        return;
      }
      const selection = product_codes.join(",");
      if (retry.current?.selection!==selection) retry.current={selection,key:crypto.randomUUID()};
      await billingRequest({action:"invoice",product_codes,request_key:retry.current.key});
      return;
    }
    setBusy(true);
    setError("");
    setTotal(null);
    try {
      const response = await fetch(`/api/v1/organizations/${org}/agent-marketplace`,{
        method:"POST",
        headers:{"Content-Type":"application/json","X-CSRF-Token":csrf()},
        body:JSON.stringify({product_codes}),
        signal:AbortSignal.timeout(8000),
      });
      if (!response.ok) throw new Error(`Quote request failed: ${response.status}`);
      const result = await response.json();
      setTotal(result.monthly_total_kopecks);
    } catch {
      setError("Не удалось рассчитать стоимость. Попробуйте ещё раз.");
    } finally {
      setBusy(false);
    }
  }

  return <section className="panel commercial-panel" aria-labelledby="marketplace-heading">
    <h2 id="marketplace-heading">Маркетплейс AI-агентов</h2>
    {history?.access_model==="full_business"&&<p>Полный бизнес · все семь агентов</p>}
    {history?.access_model==="legacy"&&<p>Доступ предоставлен по действующему плану организации.</p>}
    {history?.access_model==="synthetic"&&<p>В тестовой организации действует демонстрационный доступ.</p>}
    {history?.test_checkout===false&&<p>Можно рассчитать стоимость выбранных агентов. Оплата пока недоступна.</p>}
    {history&&<p>Доступны сейчас {history.active_products.map(code=>names[code]??code).join(", ")||"нет активных индивидуальных подписок"}</p>}
    <form onSubmit={quote} onChange={()=>{setTotal(null);setError("");}}>
      <fieldset disabled={busy}>
        <legend>Выберите подписку</legend>
        {marketplace.full_business&&<label>
          <input type="checkbox" checked={fullBusiness} onChange={event=>setFullBusiness(event.target.checked)}/>
          {" "}Полный бизнес · все семь агентов · {money.format(marketplace.full_business.monthly_price_kopecks/100)} в месяц
        </label>}
        {history?.test_checkout&&marketplace.full_business&&<p>Смена тарифа доступна после окончания оплаченного периода. Если включено автопродление, отключите его заранее.</p>}
        {marketplace.products.map(product=><div key={product.agent_id}>
          <label><input type="checkbox" disabled={fullBusiness} name="agent" value={product.code}/> {names[product.code]??product.code}
            {" · "}{money.format(product.monthly_price_kopecks/100)} в месяц</label>
          {history?.active_products.includes(product.code)&&<span> · Активен</span>}
        </div>)}
        <button type="submit">{busy?"Подождите…":"Рассчитать стоимость"}</button>
        {history?.test_checkout&&<button type="submit" value="invoice">Выставить тестовый счёт</button>}
      </fieldset>
    </form>
    {total!==null&&<p role="status">Стоимость в месяц {money.format(total/100)}</p>}
    {history?.test_checkout&&<section aria-label="Тестовые счета">
      <h3>Тестовые счета</h3>
      <button type="button" disabled={busy} onClick={()=>void billingRequest()}>Обновить счета</button>
      {history.invoices.some(invoice=>invoice.status==="paid"||invoice.status==="partially_refunded")&&
        <button type="button" disabled={busy} onClick={()=>void billingRequest({action:"renewal",auto_renew:!history.auto_renew})}>
          {history.auto_renew?"Отменить автопродление":"Разрешить автопродление"}
        </button>}
      <ul>{history.invoices.map(invoice=><li key={invoice.id}>
        {new Intl.DateTimeFormat("ru-RU").format(new Date(invoice.created_at))} · {invoiceStatus[invoice.status]} · {money.format(invoice.amount/100)}
        {invoice.refunded>0&&<span> · возврат {money.format(invoice.refunded/100)}</span>}
        <ul>{invoice.lines.map(line=><li key={line.product_code}>
          {names[line.product_code]??line.product_code}
          {line.ends_at&&invoice.status!=="refunded"&&<span> · до {new Intl.DateTimeFormat("ru-RU").format(new Date(line.ends_at))}</span>}
        </li>)}</ul>
      </li>)}</ul>
    </section>}
    {error&&<p role="alert">{error}</p>}
  </section>;
}
