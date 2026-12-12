import {publicMetadata} from "@/lib/public-site";
import Link from "next/link";
import {PublicDashboardPreview} from "@/components/PublicDashboardPreview";
import {Icon, type IconName} from "@/components/ProductUI";

export const metadata=publicMetadata("/", "Главная", "Семь AI-агентов для продаж, поддержки, каталога и управления бизнесом. Изучите возможности и демонстрацию AI Business Assistant.");

const highlights: {icon:IconName; title:string; copy:string; href:string}[] = [
  {icon:"bolt", title:"AI-ассистенты", copy:"Обрабатывайте обращения, отвечайте на вопросы и готовьте заявки с AI-агентами.", href:"/features"},
  {icon:"layers", title:"Управление бизнесом", copy:"Клиенты, заказы, товары и остатки в одном рабочем пространстве.", href:"/solutions"},
  {icon:"channels", title:"Интеграции", copy:"Проверяйте работу Telegram, WhatsApp и Instagram в тестовом режиме.", href:"#channels"},
  {icon:"analytics", title:"Аналитика и рост", copy:"Отслеживайте обращения и анализируйте результаты по доступным данным.", href:"/features#workflows-title"},
];

export default function Home() {
  return <main id="main" tabIndex={-1} className="approved-home">
    <section className="approved-hero" aria-labelledby="hero-title">
      <div className="approved-hero-copy">
        <p className="hero-label"><Icon name="ai"/>AI-платформа для бизнеса</p>
        <h1 id="hero-title">ИИ-ассистенты для роста вашего <span>бизнеса</span></h1>
        <p className="hero-description">Автоматизируйте общение с клиентами, управляйте продажами, заказами и операциями в единой платформе с искусственным интеллектом.</p>
        <div className="hero-actions">
          <Link prefetch={false} className="button primary" href="/dashboard/demo"><Icon name="play"/>Посмотреть демо</Link>
        </div>
        <ul className="hero-benefits">
          {["Настройка бизнеса","Команда агентов","Согласования"].map(benefit=><li key={benefit}><Icon name="check"/>{benefit}</li>)}
        </ul>
      </div>
      <PublicDashboardPreview/>
    </section>
    <section className="home-capabilities" id="capabilities" aria-labelledby="capabilities-title">
      <div className="capabilities-heading">
        <h2 id="capabilities-title">Всё для эффективного <span>управления бизнесом</span></h2>
        <p>Единая платформа, которая объединяет клиентов, продажи, процессы и искусственный интеллект.</p>
      </div>
      <div className="approved-highlights">
        {highlights.map(({icon,title,copy,href}) => <Link prefetch={false} className="approved-highlight" href={href} key={title}>
          <span className="approved-feature-icon"><Icon name={icon}/></span>
          <h3>{title}</h3><p>{copy}</p>
        </Link>)}
      </div>
    </section>
    <section className="approved-home-details" aria-label="Работа платформы">
      <article id="workflow" className="panel"><h2>Как работают AI-агенты</h2><ol>
        <li>Клиент задаёт вопрос о товаре или услуге.</li>
        <li>AI-команда использует данные организации и готовит ответ или поручение.</li>
        <li>Сотрудник проверяет и согласовывает действия, которые требуют подтверждения.</li>
      </ol><p>Демонстрация использует тестовые данные. Сообщения клиентам из неё не отправляются.</p></article>
      <article id="channels" className="panel"><h2>Каналы связи</h2>
        <ul className="approved-channel-list">
          {([["telegram","Telegram"],["whatsapp","WhatsApp"],["instagram","Instagram"]] as const).map(([id,name]) =>
            <li key={id}><span className="channel-icon"><Icon name={id}/></span><strong>{name}</strong><span>Тестовый режим</span></li>)}
        </ul>
        <p>Рабочее подключение и доступные операции проверяются отдельно для каждой организации.</p>
      </article>
    </section>
  </main>;
}
