import Link from "next/link";
import {AgentIcon, channelLabels, Icon, StatusBadge} from "./ProductUI";
import {intelligenceTeam} from "./IntelligenceCore";
import type {Conversation} from "@/lib/workflows";

export type DashboardAgent = {id:string; name:string; enabled:boolean};
export type DashboardTask = {id:string; agent_id:string; action:string; status:string; created_at:string};

const names = new Map<string,string>(intelligenceTeam.map(agent=>[agent.id,agent.name]));
const channels = ["telegram","whatsapp","instagram","internal_chat"] as const;
const taskLabels:Record<string,string> = {completed:"Выполнено", waiting_approval:"Требует согласования", running:"В работе", queued:"В очереди", pending:"В очереди", failed:"Ошибка", cancelled:"Отменено"};
const actionLabels:Record<string,string> = {
  delegate_service:"Передать заявку на услугу", summarize_conversation:"Подготовить сводку диалога",
  daily_report:"Подготовить дневной отчёт", business_overview:"Подготовить обзор бизнеса",
  draft_campaign:"Подготовить черновик кампании", process_message:"Обработать сообщение",
};

export function DashboardActivity({conversations,agents,tasks,org}:{
  conversations:Conversation[] | null; agents:DashboardAgent[] | null; tasks:DashboardTask[] | null; org:string;
}) {
  const conversationsHref = `/dashboard/conversations?org=${org}`;
  const agentHref = `/dashboard/command?org=${org}`;
  const counts = channels.map(id => conversations?.filter(row => row.channel === id).length ?? 0);
  const total = counts.reduce((sum,n) => sum + n,0);
  const colors = ["#0097fe","#67bcf6","#318ce2","#a4d8ff"];
  const segments = counts.map((count,i) => {
    const start = counts.slice(0,i).reduce((sum,n)=>sum+n,0);
    return `${colors[i]} ${start/total*100}% ${(start+count)/total*100}%`;
  });
  const dateFormat = new Intl.DateTimeFormat("ru-RU",{day:"numeric",month:"short",timeZone:"UTC"});
  const now = new Date();
  const days = Array.from({length:7},(_,i) => {
    const key = new Date(Date.UTC(now.getUTCFullYear(),now.getUTCMonth(),now.getUTCDate()-6+i));
    const iso = key.toISOString().slice(0,10);
    return {label:dateFormat.format(key), count:conversations?.filter(row=>row.updated_at?.slice(0,10)===iso).length??0};
  });
  const max = Math.max(1,...days.map(day=>day.count));
  return <section className="approved-overview-grid" id="activity" aria-label="Обзор активности">
    <article className="panel activity-panel">
      <div className="section-heading"><h2>Активность обращений</h2><span className="stage-tag">Последние 7 дней</span></div>
      {conversations?.length ? <><div className="activity-plot" aria-hidden="true">
        <svg viewBox="0 0 600 155" preserveAspectRatio="none">
          {[0,1,2,3,4].map(y=><line key={y} x1="0" x2="600" y1={y*36+5} y2={y*36+5}/>)}
          <polygon points={`0,150 ${days.map((day,i)=>`${i*100},${148-day.count/max*140}`).join(" ")} 600,150`}/>
          <polyline points={days.map((day,i)=>`${i*100},${148-day.count/max*140}`).join(" ")}/>
        </svg>
        <div>{days.map(day=><span key={day.label}>{day.label}</span>)}</div>
      </div><p className="sr-only">{days.map(day=>`${day.label}: ${day.count}`).join("; ")}</p>
      <p className="field-hint">По дате обновления загруженных диалогов · UTC</p></>
        : <p className="approved-empty">{conversations ? "Диалогов для графика пока нет." : "Данные об активности недоступны."}</p>}
    </article>
    <article className="panel activity-panel">
      <h2>Каналы обращений</h2>
      <div className="approved-channels">
        <div className="channel-chart" style={total ? {background:`conic-gradient(${segments.join(",")})`} : undefined} aria-hidden="true"><div><strong>{conversations ? total : "—"}</strong><small>в выборке</small></div></div>
        <ul>{channels.slice(0, counts[3] ? 4 : 3).map((id,i)=><li key={id}><span style={{color:colors[i]}}>{id === "internal_chat" ? <Icon name="chat"/> : <Icon name={id}/>}</span><span>{channelLabels[id]}</span><span>{conversations ? counts[i] : "—"}</span></li>)}</ul>
      </div>
    </article>
    <article className="panel activity-panel">
      <div className="section-heading"><h2>Последние задачи</h2><Link prefetch={false} href={agentHref}>Все задачи <Icon name="arrow"/></Link></div>
      {tasks?.length ? <ul className="approved-rows">{tasks.slice(0,4).map(task=><li key={task.id}>
        <AgentIcon id={task.agent_id}/><div><strong>{actionLabels[task.action] ?? "Поручение агента"}</strong><p>{names.get(task.agent_id) ?? agents?.find(a=>a.id===task.agent_id)?.name ?? "AI-агент"}</p></div>
        <StatusBadge tone={task.status === "completed" ? "positive" : task.status === "failed" ? "danger" : "neutral"}>{taskLabels[task.status] ?? "Статус уточняется"}</StatusBadge>
      </li>)}</ul> : <p className="approved-empty">{tasks ? "Задач пока нет." : "Задачи недоступны для просмотра."}</p>}
    </article>
    <article className="panel activity-panel">
      <div className="section-heading"><h2>AI-агенты</h2><Link prefetch={false} href={agentHref}>Настроить <Icon name="arrow"/></Link></div>
      {agents?.length ? <ul className="approved-rows">{agents.map(a=><li key={a.id}><AgentIcon id={a.id}/><strong>{names.get(a.id) ?? a.name}</strong><StatusBadge tone={a.enabled?"positive":"neutral"}>{a.enabled?"Включён":"Отключён"}</StatusBadge></li>)}</ul> : <p className="approved-empty">Состояние AI-команды недоступно.</p>}
    </article>
    {conversations?.length ? <Link prefetch={false} className="overview-conversation-link" href={conversationsHref}>Открыть диалоги <Icon name="arrow"/></Link> : null}
  </section>;
}
