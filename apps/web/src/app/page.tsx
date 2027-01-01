import {publicMetadata} from "@/lib/public-site";
import Link from "next/link";
import {AgentShowcase} from "@/components/AgentShowcase";
import {PublicDashboardPreview} from "@/components/PublicDashboardPreview";
import {Icon, type IconName} from "@/components/ProductUI";

export const metadata=publicMetadata("/", "Главная", "Заявки, продажи, каталог и аналитика для торговли и услуг. Семь AI-агентов помогают работать с клиентами и готовят решения на согласование.");

const highlights: {icon:IconName; title:string; copy:string; href:string}[] = [
  {icon:"chat",title:"Диалоги",copy:"Смотрите историю общения и подключайтесь к разговору, когда нужен сотрудник.",href:"/features"},
  {icon:"orders",title:"Заявки и заказы",copy:"Проверяйте состав заказа и цену до подтверждения резерва.",href:"/solutions"},
  {icon:"catalog",title:"Товары и остатки",copy:"Загрузите каталог из Excel и следите за тем, какие позиции пора обновить.",href:"/resources#start"},
  {icon:"analytics",title:"Аналитика",copy:"Сравнивайте активность по дням и смотрите, откуда приходят обращения.",href:"/features#workflows-title"},
];

export default function Home() {
  const reviewMode=process.env.ABA_PUBLIC_REVIEW_MODE==="true";
  return <main id="main" tabIndex={-1} className="aba-home">
    <link rel="preload" as="image" href="/brand/ridges-mobile.webp" media="(width <= 560px)" fetchPriority="high"/>
    <link rel="preload" as="image" href="/brand/ridges.webp" media="(width > 560px)" fetchPriority="high"/>
    <section className="aba-hero" aria-labelledby="hero-title">
      <div className="aba-wrap aba-hero-inner">
        <div className="aba-intro">
          <h1 id="hero-title">Весь бизнес<br/> <span>в одном окне</span></h1>
          <p>AI-агенты отвечают клиентам, проверяют наличие товаров и готовят заказы. Вы видите каждую заявку и решаете, что подтвердить.</p>
          <div className="aba-actions">
            {reviewMode?<><Link prefetch={false} className="button primary" href="/pricing">Посмотреть тарифы <Icon name="arrow"/></Link><span className="button secondary" aria-disabled="true">Регистрация закрыта на время модерации</span></>:<><Link prefetch={false} className="button primary" href="/register">Создать кабинет <Icon name="arrow"/></Link>
            <Link prefetch={false} className="button secondary" href="/demo"><Icon name="play"/>Посмотреть демо</Link></>}
          </div>
          {!reviewMode&&<p className="aba-demo-note">Демо можно открыть без входа в аккаунт. <Link prefetch={false} href="/resources#demo">Как получить доступ</Link></p>}
        </div>
        <PublicDashboardPreview/>
      </div>
    </section>
    <section className="aba-channels" id="channels" aria-label="Каналы связи">
      <div className="aba-wrap"><div><h2>Каналы связи</h2><p>Доступны для тестирования</p></div>
      <ul>{([["telegram","Telegram"],["whatsapp","WhatsApp"],["instagram","Instagram"]] as const).map(([id,name])=>
        <li key={id} data-channel={id}><Icon name={id}/><strong>{name}</strong><span className="sr-only">Тестовый режим</span></li>)}</ul>
        {!reviewMode&&<Link prefetch={false} href="/resources#integrations">Как подключить <Icon name="arrow"/></Link>}</div>
    </section>
    <section id="ai-team" className="aba-wrap aba-section" aria-labelledby="team-heading">
      <div className="aba-section-head"><div><h2 id="team-heading">Что можно поручить агентам</h2>
      <p>Выберите направление и посмотрите, как агент решит задачу.</p></div>
      {!reviewMode&&<Link prefetch={false} href="/features" className="openui-text-link">Все возможности <Icon name="arrow"/></Link>}</div>
      <AgentShowcase/>
    </section>
    <section className="aba-capabilities" id="capabilities" aria-labelledby="capabilities-title">
      <div className="aba-wrap aba-section"><h2 id="capabilities-title">Рабочие инструменты</h2>
        <div className="aba-tools">{highlights.map(({icon,title,copy,href})=>reviewMode?
          <article key={title}><Icon name={icon}/><h3>{title}</h3><p>{copy}</p></article>:
          <Link prefetch={false} href={href} key={title}><Icon name={icon}/><h3>{title}<Icon name="arrow"/></h3><p>{copy}</p></Link>)}
        </div>
      </div>
    </section>
    <section className="aba-wrap aba-final" id="workflow">
      <div><h2>Соберите свою команду</h2><p>Начните с одного специалиста или подключите всех семерых.</p></div>
      <Link prefetch={false} href="/pricing" className="button primary">Рассчитать стоимость <Icon name="arrow"/></Link>
    </section>
  </main>;
}
