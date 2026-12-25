"use client";

import {useId,useRef,useState,type KeyboardEvent} from "react";
import Link from "next/link";
import {intelligenceTeam} from "./IntelligenceCore";
import {AgentIcon,Icon} from "./ProductUI";

type AgentId = typeof intelligenceTeam[number]["id"];

// Illustrative scenarios only. No account data, agent execution or network requests.
const examples: Record<AgentId,{request:string;result:string;boundary:string}> = {
  customer:{request:"Есть чёрные наушники Air One до 8 000 ₽?",result:"Да, чёрные Air One есть в наличии. Цена — 7 990 ₽. Подготовить заявку на самовывоз?",boundary:"Если остатки неизвестны, агент уточнит их у сотрудника."},
  sales:{request:"Подберите смартфон и зарядку в пределах 30 000 ₽.",result:"Nova 128 ГБ и зарядка на 65 Вт обойдутся в 27 980 ₽. До лимита останется 2 020 ₽.",boundary:"Сотрудник проверяет комплектацию и подтверждает заказ."},
  product_inventory:{request:"Что заканчивается в отделе аудио?",result:"Колонок Sound Mini больше нет. Наушников Air One осталось 26 пар.",boundary:"Для изменения остатков нужны права сотрудника."},
  business_manager:{request:"С чего начать рабочий день?",result:"Три заказа ждут подтверждения. Сначала проверьте заявку на 14 990 ₽, затем две карточки без цены.",boundary:"Приоритеты и окончательные решения остаются за вами."},
  finance:{request:"Сколько поступило за неделю?",result:"За семь дней поступило 256 800 ₽. Самый высокий показатель в воскресенье — 56 700 ₽.",boundary:"В расчёт входят только операции, которые есть в системе."},
  marketing:{request:"Напиши короткий пост о поступлении Air One.",result:"Air One снова в наличии. Чёрные беспроводные наушники за 7 990 ₽. Напишите нам, чтобы выбрать время самовывоза.",boundary:"Вы проверяете текст перед публикацией."},
  analytics:{request:"Откуда чаще всего пишут клиенты?",result:"Из 42 диалогов 24 пришли из Telegram, 11 из WhatsApp и 7 из Instagram. На Telegram приходится 57%.",boundary:"Для сравнения используются доступные диалоги за выбранный период."},
};

const order:AgentId[] = ["customer","sales","product_inventory","business_manager","finance","marketing","analytics"];
const agents = order.map(id=>intelligenceTeam.find(agent=>agent.id===id)!);

export function AgentShowcase({heading: Heading = "h3"}: {heading?: "h2" | "h3"} = {}) {
  const uid=useId();
  const [selected,setSelected]=useState(0);
  const buttons=useRef<Array<HTMLButtonElement|null>>([]);
  const active=agents[selected];
  const example=examples[active.id];
  const panelId=uid+"-panel";
  function handleKey(event:KeyboardEvent<HTMLButtonElement>,index:number) {
    let next:number;
    switch(event.key) {
      case "ArrowRight": case "ArrowDown": next=(index+1)%agents.length;break;
      case "ArrowLeft": case "ArrowUp": next=(index+agents.length-1)%agents.length;break;
      case "Home": next=0;break;
      case "End": next=agents.length-1;break;
      default:return;
    }
    event.preventDefault();
    setSelected(next);
    buttons.current[next]?.focus();
  }
  return <div className="openui-agent-showcase">
    <div className="openui-agent-tabs" role="tablist" aria-label="Специализации AI-агентов" aria-orientation="vertical">
      {agents.map((agent,index)=><button key={agent.id} ref={element=>{buttons.current[index]=element;}}
        type="button" className="openui-agent-tab" role="tab" id={uid+"-tab-"+index}
        aria-selected={selected===index} aria-controls={panelId} tabIndex={selected===index?0:-1}
        onClick={()=>setSelected(index)} onKeyDown={event=>handleKey(event,index)}>
        <span className="openui-agent-icon"><AgentIcon id={agent.id}/></span>
        <span>{agent.name}</span><Icon name="chevron"/>
      </button>)}
    </div>
    <div className="openui-agent-detail" role="tabpanel" id={panelId} aria-labelledby={uid+"-tab-"+selected} tabIndex={0}>
      <div className="openui-agent-detail-content" key={active.id}>
        <div className="openui-agent-detail-top">
          <span className="openui-agent-symbol"><AgentIcon id={active.id}/></span>
          <div><Heading>{active.name}</Heading></div>
        </div>
        <p className="openui-agent-role">{active.role}</p>
        <div className="openui-example">
          <p className="openui-overline">Пример для магазина электроники</p>
          <p className="openui-example-request"><Icon name="chat"/><span><small>Запрос</small>{example.request}</span></p>
          <p className="openui-example-result"><Icon name="check"/><span><small>Результат</small>{example.result}</span></p>
        </div>
        <p className="openui-boundary"><Icon name="shield"/><span>{example.boundary}</span></p>
      </div>
      <Link prefetch={false} href="/pricing" className="button primary openui-agent-cta">Сравнить тарифы <Icon name="arrow"/></Link>
    </div>
  </div>;
}
