"use client";

import {useEffect,useRef,useState} from "react";
import {csrf} from "./IdentityForm";
import {SubscriptionPicker} from "./SubscriptionPicker";
import type {Marketplace} from "@/lib/subscriptions";

type Line = {product_code:string; amount:number; starts_at:string|null; ends_at:string|null};
type Invoice = {
  id:string; amount:number; refunded:number; status:"cancelled"|"pending"|"paid"|"partially_refunded"|"refunded";
  created_at:string; lines:Line[];
};
type Billing = {commercial_checkout?:boolean;test_checkout:boolean; access_model:"individual"|"full_business"|"legacy"|"synthetic"|"unavailable"; auto_renew:boolean; active_products:string[]; invoices:Invoice[]};
type Confirmation = {version:string;codes:string[];total:number};

const invoiceStatus = {
  cancelled:"Отменён", pending:"Ожидает платежа", paid:"Оплачен", partially_refunded:"Частичный возврат", refunded:"Возвращён",
};
const names:Record<string,string> = {
  CUSTOMER_SUPPORT:"Поддержка клиентов", SALES:"Продажи", INVENTORY:"Товары и остатки",
  MARKETING:"Маркетинг", FINANCE:"Финансы", ANALYTICS:"Аналитика", BUSINESS_MANAGER:"Управление бизнесом",
  FULL_BUSINESS:"Полный бизнес",
};

export function AgentMarketplace({org,marketplace,billing}:{org:string;marketplace:Marketplace;billing:Billing|null}) {
  const [history,setHistory] = useState(billing);
  const [now,setNow] = useState<number|null>(null);
  useEffect(()=>{
    // Read the clock after hydration; UTC timestamps come from the backend.
    const refresh = () => setNow(Date.now());
    const timer = window.setTimeout(refresh,0);
    const interval = window.setInterval(refresh,30_000);
    return ()=>{window.clearTimeout(timer);window.clearInterval(interval);};
  },[]);
  const retry = useRef<{selection:string;key:string}|null>(null);
  const running = useRef(false);
  const [confirmation,setConfirmation] = useState<Confirmation|null>(null);
  const [offer,setOffer]=useState(false);
  const [notice,setNotice] = useState("");
  const [error,setError] = useState("");
  const [busy,setBusy] = useState(false);
  const root = `/api/v1/organizations/${org}`;
  const money = (amount:number) => new Intl.NumberFormat("ru-RU",{style:"currency",currency:marketplace.currency,maximumFractionDigits:2}).format(amount/100);
  const day = (value:string) => new Intl.DateTimeFormat("ru-RU").format(new Date(value));
  const pending = history?.invoices.some(invoice=>invoice.status==="pending");
  const active = history?.active_products ?? [];
  const full = history?.access_model==="full_business";
  const paidLines = (history?.invoices ?? []).filter(i=>i.status==="paid"||i.status==="partially_refunded")
    .flatMap(i=>i.lines).filter(line=>now!==null && line.ends_at && line.starts_at && Date.parse(line.starts_at)<=now && Date.parse(line.ends_at)>now
      && (full ? line.product_code===marketplace.full_business?.code : active.includes(line.product_code)));
  const currentLines = [...new Map(paidLines.map(line=>[line.product_code,line])).values()];
  const ends = [...new Set(currentLines.map(l=>l.ends_at!))].sort();
  const bill = active.length && (full ? marketplace.full_business : true)
    ? full ? marketplace.full_business!.monthly_price_kopecks : marketplace.products.filter(p=>active.includes(p.code)).reduce((sum,p)=>sum+p.monthly_price_kopecks,0)
    : null;

  async function api(endpoint:string, command?:Record<string,unknown>) {
    const response = await fetch(root+endpoint,{
      method:command?"POST":"GET",
      headers:command?{"Content-Type":"application/json","X-CSRF-Token":csrf()}:undefined,
      body:command?JSON.stringify(command):undefined,
      signal:AbortSignal.timeout(8000),
    });
    const data = await response.json();
    if (!response.ok) throw new Error(data.error?.message??"Счета временно недоступны.");
    return data;
  }

  async function run(action:()=>Promise<void>) {
    if (running.current) return;
    running.current = true;
    setBusy(true);
    setError("");
    setNotice("");
    try { await action(); }
    catch (reason) {setError(reason instanceof Error?reason.message:"Счета временно недоступны.");}
    finally {
      setNow(Date.now());
      running.current=false;
      setBusy(false);
    }
  }

  function review(codes:string[],total:number) {
    void run(async()=>{
      const quote = await api("/agent-marketplace",{product_codes:codes});
      if (quote.monthly_total_kopecks!==total || quote.currency!==marketplace.currency) {
        throw new Error("Цена изменилась. Обновите страницу для нового расчёта.");
      }
      const options=await fetch("/api/v1/auth/registration-options",{cache:"no-store"}).then(r=>r.json());
      if(!options.legal?.version)throw Error("Действующая оферта недоступна.");
      setOffer(false);
      setConfirmation({codes,total,version:options.legal.version});
    });
  }

  function invoice(order:Confirmation) {
    void run(async()=>{
      const selection = order.codes.join(",");
      if (retry.current?.selection!==selection) retry.current={selection,key:crypto.randomUUID()};
      const result:Billing & {confirmation_url?:string;status?:string} = await api("/agent-billing",{action:"invoice",offer_version:order.version,product_codes:order.codes,request_key:retry.current.key});
      if(history?.commercial_checkout){
        if(result.status==="pending" && result.confirmation_url){
          const url=new URL(result.confirmation_url);
          if(url.protocol!=="https:"||url.username||url.password||url.port||
            (url.hostname!=="yookassa.ru"&&!url.hostname.endsWith(".yookassa.ru")))throw new Error("Не удалось проверить адрес оплаты.");
          window.location.assign(url.href);
          return;
        }
        setHistory(await api("/agent-billing"));
        setConfirmation(null);
        setNotice("Статус счёта обновлён. Доступ изменится после подтверждения провайдера.");
        return;
      }
      retry.current=null;
      setConfirmation(null);
      setHistory(previous=>({...result,invoices:[
        ...result.invoices,...(previous?.invoices??[]).filter(item=>!result.invoices.some(created=>created.id===item.id)),
      ]}));
      setNotice("Тестовый счёт создан. Доступ изменится после подтверждённого тестового платежа.");
    });
  }

  return <section id="agent-subscription" className="panel commercial-panel" aria-labelledby="marketplace-heading">
    <h2 id="marketplace-heading">Подписка на AI-агентов</h2>
    <div className="public-card">
      <h3>Текущий доступ</h3>
      <p>{full?"Полный бизнес":active.length?"Индивидуальная":history?.access_model==="legacy"?"Действующий план организации":
        history?.access_model==="synthetic"?"Демонстрационный доступ":history?"Нет активной подписки":"Статус подписки временно недоступен"}</p>
      {active.length>0&&<p>Активные агенты: {active.map(code=>names[code]??code).join(", ")}.</p>}
      {bill!==null&&<p>{money(bill)} в месяц по текущему тарифу.</p>}
      {ends.length===1&&<p>Оплаченный период до {day(ends[0])}.</p>}
      {ends.length>1&&<ul>{currentLines.map(l=><li key={l.product_code}>{names[l.product_code]} · до {day(l.ends_at!)}</li>)}</ul>}
      {pending&&<p>Есть счёт, ожидающий подтверждения.</p>}
    </div>
    <p>Переход между тарифами доступен после окончания оплаченного периода. Чтобы сменить тариф, заранее отключите автопродление. Подключение дополнительных агентов оформляется отдельно.</p>
    <SubscriptionPicker marketplace={marketplace}>{(codes,total)=><div className="subscription-actions">
      {history?.test_checkout || history?.commercial_checkout
        ? <button className="button primary" disabled={!codes.length||busy||pending||confirmation!==null} onClick={()=>review(codes,total)}>
          {busy?"Подождите…":history.commercial_checkout?"Проверить и оформить счёт":"Проверить и оформить тестовый счёт"}
        </button>
        : <p>Онлайн-оплата недоступна. Выбор тарифа сохранён в этом браузере.</p>}
    </div>}</SubscriptionPicker>
    {confirmation&&<section className="public-card" aria-label={history?.commercial_checkout?"Подтверждение счёта":"Подтверждение тестового счёта"}>
      <h3>Проверьте тестовый счёт</h3>
      <p>{confirmation.codes.map(code=>names[code]??code).join(", ")} · {money(confirmation.total)} за месяц.</p>
      <p>{history?.commercial_checkout?"Оплата на защищённой странице ЮKassa.":"Тестовый счёт не запускает списание."}</p><label><input type="checkbox" checked={offer} onChange={e=>setOffer(e.target.checked)}/> Принимаю <a href={"/legal/offer?v="+confirmation.version} target="_blank" rel="noreferrer">публичную оферту</a></label>
      <div className="subscription-actions">
        <button className="button primary" disabled={busy||!offer} onClick={()=>invoice(confirmation)}>{history?.commercial_checkout?"Перейти к оплате":"Создать тестовый счёт"}</button>
        <button className="button secondary" disabled={busy} onClick={()=>{setConfirmation(null);setNotice("Оформление отменено. Счёт не создан.");}}>Отменить оформление</button>
      </div>
    </section>}
    {(history?.test_checkout||history?.commercial_checkout)&&<section aria-label={history.commercial_checkout?"Счета":"Тестовые счета"}>
      <h3>{history.commercial_checkout?"Счета":"Тестовые счета"}</h3>
      <div className="subscription-actions">
        <button type="button" className="button secondary" disabled={busy} onClick={()=>void run(async()=>setHistory(await api("/agent-billing")))}>Обновить счета</button>
        {history.test_checkout&&history.invoices.some(invoice=>invoice.status==="paid"||invoice.status==="partially_refunded")&&
          <button type="button" className="button secondary" disabled={busy} onClick={()=>void run(async()=>setHistory(await api("/agent-billing",{action:"renewal",auto_renew:!history.auto_renew})))}>
            {history.auto_renew?"Отменить автопродление":"Разрешить автопродление"}
          </button>}
      </div>
      <ul>{history.invoices.map(invoice=><li key={invoice.id}>
        {day(invoice.created_at)} · {invoiceStatus[invoice.status]} · {money(invoice.amount)}
        {invoice.refunded>0&&<span> · возврат {money(invoice.refunded)}</span>}
        <ul>{invoice.lines.map(line=><li key={line.product_code}>
          {names[line.product_code]??line.product_code}
          {line.ends_at&&invoice.status!=="refunded"&&<span> · до {day(line.ends_at)}</span>}
        </li>)}</ul>
      </li>)}</ul>
    </section>}
    {notice&&<p role="status">{notice}</p>}
    {error&&<p role="alert">{error}</p>}
  </section>;
}
