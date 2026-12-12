import {BrandMark} from "./BrandMark";
import {DashboardPlot} from "./DashboardPlot";
import {Icon, type IconName, StatusBadge} from "./ProductUI";

const metrics = [
  ["chat","Тестовые обращения","42"], ["orders","Заказы","8"],
  ["user","Клиенты","16"], ["finance","Поступления","48 300 ₽"],
] satisfies [IconName,string,string][];
const destinations = [
  ["home","Главная"], ["robot","AI-агенты"], ["chat","Диалоги"], ["user","Клиенты"],
  ["orders","Заказы"], ["catalog","Каталог"], ["analytics","Аналитика"], ["layers","Интеграции"],
] satisfies [IconName,string][];
const sampleTrend = [2,3,4,9,5,8,11].map((count,index)=>({label:["Пн","Вт","Ср","Чт","Пт","Сб","Вс"][index],count}));
const channels = [["Telegram",24],["WhatsApp",11],["Instagram",7]] as const;
const orders = [["Диагностика","На согласовании"],["Замена масла","В работе"],["Ремонт подвески","Завершён"]] as const;

// Presentation only. This component takes no account data and calls no API.
export function PublicDashboardPreview() {
  return <figure className="public-dashboard-preview">
    <figcaption className="sample-caption">Демо · синтетические данные</figcaption>
    <div className="sample-sidebar">
      <strong><BrandMark/> AI Business Assistant</strong>
      <ul>{destinations.map(([icon,name])=><li key={name}><Icon name={icon}/>{name}</li>)}</ul>
      <span className="sample-settings"><Icon name="settings"/>Настройки</span>
    </div>
    <div className="sample-workspace">
      <div className="sample-title">
        <div><strong>Главная</strong><p>Обзор работы бизнеса</p></div>
      </div>
      <dl className="sample-metrics">{metrics.map(([icon,title,value])=><div key={title}>
        <Icon name={icon}/><dt>{title}</dt><dd>{value}</dd>
      </div>)}</dl>
      <div className="sample-panels">
        <section className="panel sample-activity"><h2>Динамика обращений</h2><DashboardPlot points={sampleTrend}/></section>
        <section className="panel sample-channels"><h2>Каналы обращений</h2>
          <div className="sample-channel-body"><div className="channel-chart"><div><strong>42</strong><small>всего</small></div></div>
            <ul>{channels.map(([channel,count])=><li key={channel}><span>{channel}</span><b>{count}</b></li>)}</ul>
          </div>
        </section>
        <section className="panel sample-orders"><h2>Последние заказы</h2>
          <ul>{orders.map(([name,status])=><li key={name}>{name}<StatusBadge tone={status==="В работе"?"positive":"neutral"}>{status}</StatusBadge></li>)}</ul>
        </section>
        <section className="panel sample-agents"><h2>AI-агенты</h2>
          <ul><li><Icon name="chat"/>Клиенты</li><li><Icon name="sales"/>Продажи</li><li><Icon name="catalog"/>Товары и остатки</li></ul>
        </section>
      </div>
    </div>
  </figure>;
}
