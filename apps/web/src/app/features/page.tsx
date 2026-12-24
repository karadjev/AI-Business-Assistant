import {Icon, type IconName} from "@/components/ProductUI";
import {PublicAction, PublicPage} from "@/components/PublicPage";
import {AgentShowcase} from "@/components/AgentShowcase";
import {publicMetadata} from "@/lib/public-site";

const title = "Возможности";
const description = "Семь AI-агентов помогают принимать обращения, работать с каталогом и заявками и готовить решения для сотрудников.";
export const metadata = publicMetadata("/features", title, description);

const workflows:{title:string;body:string;icon:IconName}[] = [
  {title:"Работа с клиентами",body:"Диалоги, карточки товаров и заявки в одном кабинете. Сотрудник может забрать диалог и продолжить общение.",icon:"chat"},
  {title:"Автоматизация процессов",body:"Агенты используют каталог и сведения организации. Операции, требующие согласования, поступают сотруднику на проверку.",icon:"bolt"},
  {title:"Аналитика и управление",body:"Business Manager координирует поручения. Сводки показывают доступные данные и помогают найти пробелы в учёте.",icon:"analytics"},
  {title:"Интеграции",body:"Telegram, WhatsApp и Instagram доступны для тестирования. Возможность рабочего подключения проверяется для каждой организации.",icon:"channels"},
];

export default function Features() {
  return <PublicPage title={title} description={description}>
    <section className="public-section" aria-labelledby="team-title">
      <h2 id="team-title">Семь AI-агентов</h2>
      <AgentShowcase/>
      <p className="openui-disclaimer">Примеры иллюстрируют сценарии продукта. Доступность рабочих операций проверяется отдельно для организации.</p>
    </section>
    <section className="public-section" aria-labelledby="workflows-title">
      <h2 id="workflows-title">Что можно делать в кабинете</h2>
      <div className="public-grid public-grid-pairs">{workflows.map(item=><article className="public-card" key={item.title}>
        <span className="public-icon"><Icon name={item.icon}/></span><h3>{item.title}</h3><p>{item.body}</p>
      </article>)}</div>
    </section>
    <aside className="public-next"><p>Агенту нужны актуальные данные организации. Решения по заявкам и резервированию остаются у сотрудников с соответствующими правами.</p>
      <PublicAction href="/resources#start" primary>Начать работу</PublicAction></aside>
  </PublicPage>;
}
