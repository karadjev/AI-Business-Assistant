import {PublicAction, PublicPage} from "@/components/PublicPage";
import {publicMetadata} from "@/lib/public-site";

const title = "Тарифы";
const description = "Планы AI Business Assistant, доступные возможности и порядок подключения.";
export const metadata = publicMetadata("/pricing", title, description);

// Codes and display names from the existing commercial plan catalog.
const plans = [
  {id:"pilot", name:"Пилот", description:"Проверка рабочих сценариев на тестовых данных."},
  {id:"standard", name:"Стандартный", description:"Рабочий план с параметрами, заданными для организации."},
  {id:"custom", name:"Индивидуальный", description:"План с условиями, согласованными для конкретной организации."},
] as const;
const compared = [
  ["Сотрудники","Права и число мест задаются в организации."],
  ["AI-агенты и задачи","Доступ и лимиты зависят от настроек организации и подписки."],
  ["Интеграции","Тестовые каналы и допуск рабочего подключения имеют отдельные настройки."],
  ["Стоимость плана","Фиксированные публичные цены для этих планов пока не опубликованы."],
] as const;

export default function Pricing() {
  return <PublicPage title={title} description={description}>
    <section className="public-section" aria-labelledby="plans-heading">
      <h2 id="plans-heading">Планы подключения</h2>
      <div className="public-grid">{plans.map(plan=><article className="public-card public-plan" key={plan.id}>
        <h3>{plan.name}</h3><p>{plan.description}</p>
        <PublicAction href={plan.id === "pilot" ? "/resources#demo" : "/dashboard/team#subscription"}>{plan.id === "pilot" ? "Посмотреть сценарий пилота" : `Условия плана «${plan.name}» в кабинете`}</PublicAction>
      </article>)}</div>
    </section>
    <section className="public-section" aria-labelledby="compare">
      <h2 id="compare">Возможности и условия</h2>
      <p>Для стандартного и индивидуального планов владелец видит точные условия в кабинете выбранной организации.</p>
      <dl className="public-comparison">{compared.map(([name,detail])=><div key={name}><dt>{name}</dt><dd>{detail}</dd></div>)}</dl>
    </section>
    <aside className="public-next"><p>В тестовой организации доступен выбор отдельных агентов. Стоимость и период отображаются в разделе подписки кабинета. Тестовый счёт не запускает списание.</p>
      <PublicAction href="/resources#billing">О подписке</PublicAction></aside>
  </PublicPage>;
}
