import Link from "next/link";
import {AgentShowcase} from "@/components/AgentShowcase";
import {PageIntro, Icon, MetricCard, StatusBadge} from "@/components/ProductUI";
import {PublicDashboardPreview} from "@/components/PublicDashboardPreview";
import {PreviewMetrics} from "@/components/PreviewMetrics";
import "./demo.css";

export const sections = [
  {id: "overview", title: "Обзор", icon: "home", href: "/demo"},
  {id: "agents", title: "AI-агенты", icon: "robot", href: "/demo/agents"},
  {id: "catalog", title: "Каталог", icon: "catalog", href: "/demo/catalog"},
  {id: "conversations", title: "Диалоги", icon: "chat", href: "/demo/conversations"},
  {id: "analytics", title: "Аналитика", icon: "analytics", href: "/demo/analytics"},
] as const;

// These examples belong to the public bundle. They have no account or organization IDs.
const products = [
  {name: "Наушники Air One", price: "7 990 ₽", stock: 12},
  {name: "Смартфон Nova 128 ГБ", price: "25 990 ₽", stock: 4},
  {name: "Зарядное устройство 65 Вт", price: "1 990 ₽", stock: 18},
];
const conversations = [
  {channel: "Telegram", subject: "Самовывоз", question: "Есть чёрные наушники Air One?", answer: "Да, осталось 12 штук. Цена — 7 990 ₽. Подготовить заявку на самовывоз?"},
  {channel: "WhatsApp", subject: "Комплект", question: "Сколько стоит Nova с зарядкой?", answer: "Смартфон и зарядное устройство на 65 Вт стоят 27 980 ₽."},
  {channel: "Instagram", subject: "Наличие", question: "Сколько смартфонов осталось?", answer: "В магазине есть четыре смартфона Nova на 128 ГБ."},
];

function Overview() {
  return <div className="demo-overview">
    <PublicDashboardPreview/>
    <div className="demo-metrics">
      <MetricCard title="AI-агенты" value="7" caption="Примеры работы команды" href="/demo/agents" icon="robot"/>
      <MetricCard title="Каталог" value={products.length} caption="Товары и остатки" href="/demo/catalog" icon="catalog"/>
      <MetricCard title="Диалоги" value={conversations.length} caption="Примеры обращений" href="/demo/conversations" icon="chat"/>
      <MetricCard title="Аналитика" value="7 дней" caption="Поступления, заказы и обращения" href="/demo/analytics" icon="analytics"/>
    </div>
  </div>;
}

function Catalog() {
  return <div className="demo-list">
    {products.map(item => <article key={item.name} className="panel">
      <h2>{item.name}</h2>
      <strong>{item.price}</strong>
      <StatusBadge tone="positive">На складе · {item.stock} шт.</StatusBadge>
    </article>)}
  </div>;
}

function Conversations() {
  return <div className="demo-list">
    {conversations.map(chat => <details className="panel" key={chat.channel}>
      <summary><Icon name="chat"/>{chat.channel} · {chat.subject}</summary>
      <p><strong>Клиент</strong> {chat.question}</p>
      <p><strong>AI-агент</strong> {chat.answer}</p>
    </details>)}
  </div>;
}

const panels = {
  overview: <Overview/>,
  agents: <AgentShowcase heading="h2"/>,
  catalog: <Catalog/>,
  conversations: <Conversations/>,
  analytics: <figure className="aba-sample"><PreviewMetrics/><figcaption>Демо · синтетические данные</figcaption></figure>,
};

export function DemoCabinet({section}: {section: keyof typeof panels}) {
  const current = sections.find(item => item.id === section)!;
  return <main className="public-page demo-cabinet" id="main" tabIndex={-1}>
    <PageIntro eyebrow="Демонстрационный режим" title={current.title} description="Магазин электроники · синтетические данные">
      <Link className="button primary" href="/register" prefetch={false}>Создать свой кабинет</Link>
    </PageIntro>
    <nav className="section-tabs" aria-label="Разделы демо">
      {sections.map(item => <Link key={item.id} href={item.href} prefetch={false} aria-current={section === item.id ? "page" : undefined}>
        <Icon name={item.icon}/>{item.title}
      </Link>)}
    </nav>
    {panels[section]}
  </main>;
}
