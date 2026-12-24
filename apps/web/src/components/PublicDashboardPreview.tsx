"use client";
import {useState} from "react";
import {DashboardPlot} from "./DashboardPlot";
import {Icon} from "./ProductUI";

const week=["Пн","Вт","Ср","Чт","Пт","Сб","Вс"];
const series=[
  {name:"Поступления",values:[18200,31200,24800,42500,35600,47800,56700],unit:" ₽"},
  {name:"Заказы",values:[3,7,5,9,4,8,6],unit:""},
  {name:"Обращения",values:[11,18,23,16,24,31,25],unit:""}
];
export function PublicDashboardPreview() {
  const [index,select]=useState(0);
  const metric=series[index];
  return <figure className="aba-sample">
    <div className="aba-sample-head">
      <strong>Обзор бизнеса</strong>
      <span>За неделю</span>
    </div>
    <div className="aba-sample-kpis" role="group" aria-label="Показатель на графике">
      {series.map((item,i)=><button type="button" key={item.name} aria-pressed={i===index} onClick={()=>select(i)}>
        <span>{item.name}</span><strong>{item.values.reduce((s,n)=>s+n,0).toLocaleString("ru-RU")}{item.unit}</strong>
      </button>)}
    </div>
    <DashboardPlot key={metric.name} unit={metric.unit} points={metric.values.map((count,i)=>({label:week[i],count}))}/>
    <details className="aba-approval">
      <summary><span className="aba-approval-icon"><Icon name="orders"/></span>
        <span><strong>Заказ №1042</strong><small>Ждёт подтверждения</small></span><b>14 990 ₽</b><Icon name="chevron"/></summary>
      <div><strong>Беспроводные наушники · 1 шт.</strong><p>Агент проверил наличие и подготовил заявку. Сотрудник подтверждает резерв в кабинете.</p></div>
    </details>
    <figcaption>Демо · синтетические данные</figcaption>
  </figure>;
}
