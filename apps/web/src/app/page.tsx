import {publicMetadata} from "@/lib/public-site";
import Image from "next/image";
import Link from "next/link";
import {Icon, type IconName} from "@/components/ProductUI";

export const metadata=publicMetadata("/", "Главная", "Семь AI-агентов для продаж, поддержки, каталога и управления бизнесом. Изучите возможности и демонстрацию AI Business Assistant.");

const highlights: {id:string; icon:IconName; title:string; copy:string; href:string}[] = [
  {id:"agents", icon:"robot", title:"AI-агенты", copy:"Команда цифровых сотрудников для вашего бизнеса.", href:"/features"},
  {id:"analytics", icon:"analytics", title:"Аналитика", copy:"Просматривайте результаты и отчёты по работе бизнеса.", href:"/features#workflows-title"},
  {id:"automation", icon:"bolt", title:"Автоматизация", copy:"Сокращайте рутину и экономьте время.", href:"/solutions"},
  {id:"integration", icon:"layers", title:"Интеграции", copy:"Telegram, WhatsApp и Instagram в одном кабинете.", href:"#channels"},
];

export default function Home() {
  return <main id="main" tabIndex={-1} className="approved-home">
    <section className="approved-hero" aria-labelledby="hero-title">
      <div className="approved-hero-copy">
        <p className="hero-label"><span aria-hidden="true"/>AI-платформа для бизнеса</p>
        <h1 id="hero-title">Развивайте бизнес<br/>с <span>искусственным интеллектом</span></h1>
        <p className="hero-description">AI Business Assistant автоматизирует продажи, общение с клиентами,<br className="desktop-break"/> маркетинг, финансы и другие процессы в одном кабинете.</p>
        <div className="hero-actions">
          <Link prefetch={false} className="button primary" href="/dashboard/demo"><Icon name="play"/>Посмотреть демо</Link>
        </div>
      </div>
      <div className="approved-globe" aria-hidden="true">
        <Image src="/approved-home-art.webp" width={740} height={512} alt="" unoptimized preload/>
      </div>
      <div className="approved-highlights" id="capabilities">
        {highlights.map(({id, icon, title, copy, href}) => <Link prefetch={false} className={`approved-highlight highlight-${id}`} href={href} key={id}>
          <span className="approved-feature-icon"><Icon name={icon}/></span>
          <strong>{title}</strong><p>{copy}</p><span className="approved-feature-arrow"><Icon name="arrow"/></span>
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
