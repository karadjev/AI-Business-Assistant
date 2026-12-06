"use client";

import {useState,type FormEvent} from "react";
import {csrf} from "./IdentityForm";

type Product = {agent_id:string;code:string;monthly_price_kopecks:number};
export type Marketplace = {currency:string;products:Product[]};
const names:Record<string,string> = {
  CUSTOMER_SUPPORT:"Поддержка клиентов",
  SALES:"Продажи",
  INVENTORY:"Товары и остатки",
  MARKETING:"Маркетинг",
  FINANCE:"Финансы",
  ANALYTICS:"Аналитика",
  BUSINESS_MANAGER:"Управление бизнесом",
};

export function AgentMarketplace({org,marketplace}:{org:string;marketplace:Marketplace}) {
  const [total,setTotal] = useState<number|null>(null);
  const [error,setError] = useState("");
  const [busy,setBusy] = useState(false);
  const money = new Intl.NumberFormat("ru-RU",{style:"currency",currency:marketplace.currency,maximumFractionDigits:0});
  async function quote(event:FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const product_codes = new FormData(event.currentTarget).getAll("agent");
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
    <form onSubmit={quote} onChange={()=>{setTotal(null);setError("");}}>
      <fieldset disabled={busy}>
        <legend>Выберите агентов для расчёта</legend>
        {marketplace.products.map(product=><div key={product.agent_id}>
          <label><input type="checkbox" name="agent" value={product.code}/> {names[product.code]??product.code}
            {" · "}{money.format(product.monthly_price_kopecks/100)} в месяц</label>
        </div>)}
        <button type="submit">{busy?"Расчёт…":"Рассчитать стоимость"}</button>
      </fieldset>
    </form>
    {total!==null&&<p role="status">Стоимость в месяц {money.format(total/100)}</p>}
    {error&&<p role="alert">{error}</p>}
  </section>;
}
