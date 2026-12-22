"use client";

import {useState,useSyncExternalStore} from "react";
import {AgentIcon} from "./ProductUI";
import Link from "next/link";
import {readSelection,saveSelection,type Marketplace,type Selection} from "@/lib/subscriptions";

const details:Record<string,[string,string]> = {
  customer:["Поддержка клиентов","Отвечает по утверждённой базе знаний и передаёт сложные обращения сотруднику."],
  sales:["Продажи","Помогает уточнить цену и подобрать позицию из каталога."],
  product_inventory:["Товары и остатки","Проверяет карточки товаров и актуальность сведений о наличии."],
  marketing:["Маркетинг","Готовит черновики для проверки сотрудником."],
  finance:["Финансы","Показывает финансовые показатели по учтённым операциям."],
  analytics:["Аналитика","Собирает показатели по доступным данным организации."],
  business_manager:["Управление бизнесом","Собирает рекомендации и помогает составить план действий."],
};

const subscribe = () => () => {};
const snapshot = () => true;
const serverSnapshot = () => false;
const emptySelection:Selection = {full:false,codes:[]};

export function PendingSubscriptionLink({org}: {org?:string} = {}) {
  const ready = useSyncExternalStore(subscribe,snapshot,serverSnapshot);
  const draft = ready ? readSelection() : null;
  if (!draft || (!draft.full && !draft.codes.length)) return null;
  return <section className="public-next" aria-label="Сохранённый выбор подписки">
    <p>{draft.full ? "Выбран тариф «Полный бизнес»" : `Выбрано агентов · ${draft.codes.length}`}</p>
    <Link className="button primary" href={org ? `/dashboard/team?org=${org}#agent-subscription` : "/pricing"}>Продолжить выбор подписки</Link>
  </section>;
}

export function SubscriptionPicker({marketplace,children}:{marketplace:Marketplace;children?:(codes:string[],total:number)=>React.ReactNode}) {
  const hydrated = useSyncExternalStore(subscribe,snapshot,serverSnapshot);
  const [selected,setSelected] = useState<Selection|null>(null);
  const draft = selected ?? (hydrated ? readSelection() : null) ?? emptySelection;
  const full = marketplace.full_business;
  const isFull = Boolean(draft.full && full);
  const individual = marketplace.products.filter(p=>draft.codes.includes(p.code));
  const included = isFull ? marketplace.products : individual;
  const individualTotal = individual.reduce((sum,p)=>sum+p.monthly_price_kopecks,0);
  const total = isFull && full ? full.monthly_price_kopecks : individualTotal;
  const savings = full ? marketplace.products.reduce((sum,p)=>sum+p.monthly_price_kopecks,0)-full.monthly_price_kopecks : 0;
  const money = (kopecks:number) => new Intl.NumberFormat("ru-RU",{style:"currency",currency:marketplace.currency,maximumFractionDigits:2}).format(kopecks/100);
  const codes = isFull && full ? [full.code] : individual.map(p=>p.code);
  function choose(value:Selection) { setSelected(value); saveSelection(value); }

  return <div className="subscription-picker">
    <fieldset className="subscription-fieldset">
      <legend>Тарифный план</legend>
      <div className="public-grid public-grid-pairs subscription-plans">
        <label className="public-card subscription-choice">
          <input type="radio" name="subscription-plan" checked={!isFull} onChange={()=>choose({...draft,full:false})}/>
          <strong>Индивидуальная</strong>
          <span>От одного до {marketplace.products.length} агентов. Стоимость зависит от состава.</span>
          {marketplace.products.length>0&&marketplace.products.every(p=>p.monthly_price_kopecks===marketplace.products[0].monthly_price_kopecks)&&
            <small>{money(marketplace.products[0].monthly_price_kopecks)} за агента в месяц</small>}
        </label>
        {full && <label className="public-card subscription-choice">
          <input type="radio" name="subscription-plan" checked={isFull} onChange={()=>choose({...draft,full:true})}/>
          <strong>Полный бизнес</strong>
          <span>{money(full.monthly_price_kopecks)} в месяц · все {marketplace.products.length} агентов на один срок</span>
          {savings>0 && <small>Экономия {money(savings)} в месяц по сравнению с покупкой всех агентов по отдельности.</small>}
        </label>}
      </div>
    </fieldset>
    <fieldset className="subscription-fieldset" disabled={isFull}>
      <legend>AI-агенты</legend>
      <div className="public-grid agent-grid">
        {marketplace.products.map(product=>{
          const [name,description] = details[product.agent_id] ?? [product.code,""];
          return <label className="public-card subscription-choice" key={product.code}>
            <span className="public-icon"><AgentIcon id={product.agent_id}/></span>
            <input type="checkbox" checked={isFull || individual.includes(product)}
              onChange={event=>choose({full:false,codes:event.target.checked ? [...individual.map(p=>p.code),product.code] : codes.filter(code=>code!==product.code)})}/>
            <strong>{name}</strong><span>{description}</span>
            <small>{isFull ? "Входит в полный пакет" : `${money(product.monthly_price_kopecks)} в месяц`}</small>
          </label>;
        })}
      </div>
    </fieldset>
    <section className="public-next subscription-summary" aria-label="Итог подписки">
      <div role="status">
        <strong>{money(total)} в месяц</strong>
        <p>{included.length ? included.map(p=>details[p.agent_id]?.[0] ?? p.code).join(", ") : "Выберите хотя бы одного агента."}</p>
      </div>
      {!isFull && full && individualTotal>full.monthly_price_kopecks &&
        <button type="button" className="button secondary" onClick={()=>choose({...draft,full:true})}>Выбрать полный пакет и сэкономить {money(individualTotal-full.monthly_price_kopecks)}</button>}
      {children ? children(codes,total) : <div className="subscription-actions">
        <p>Онлайн-оплата пока недоступна. Выбор сохраняется в этом браузере для продолжения в кабинете.</p>
        <Link className="button primary" href="/dashboard/team#agent-subscription">Продолжить в кабинете</Link>
        <Link className="button secondary" href="/register">Зарегистрироваться</Link>
      </div>}
    </section>
  </div>;
}
