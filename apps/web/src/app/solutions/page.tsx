import {Icon, type IconName} from "@/components/ProductUI";
import {PublicAction, PublicPage} from "@/components/PublicPage";
import {publicMetadata} from "@/lib/public-site";

const title = "Решения";
const description = "Рабочие сценарии для розничной торговли, услуг и команд, которые принимают обращения клиентов.";
export const metadata = publicMetadata("/solutions", title, description);

const solutions:{title:string;body:string;icon:IconName}[] = [
  {title:"Непродовольственная розница",body:"Ведите карточки товаров, цены и остатки. Проверяйте наличие перед тем, как подтверждать заявку покупателя.",icon:"catalog"},
  {title:"Компании сферы услуг",body:"Добавляйте услуги, ресурсы и доступные интервалы. Передавайте заявки на запись сотруднику для подтверждения.",icon:"settings"},
  {title:"Интернет-магазины",body:"Загружайте каталог вручную или из таблицы. Ведите историю обращений и проверяйте согласованный состав заказа перед резервированием.",icon:"orders"},
  {title:"Отделы продаж",body:"Уточняйте запрос и готовьте предложение по каталогу. Отслеживайте заявки, ожидающие подтверждения.",icon:"sales"},
  {title:"Клиентская поддержка",body:"Используйте утверждённые ответы из базы знаний. Если информации недостаточно, передавайте диалог сотруднику.",icon:"chat"},
  {title:"Малый и средний бизнес",body:"Настраивайте права команды и согласования AI. Смотрите сводки по доступным данным организации.",icon:"analytics"},
];

export default function Solutions() {
  return <PublicPage title={title} description={description}>
    <section className="public-section" aria-labelledby="scenarios-title">
      <h2 id="scenarios-title">Сценарии по типу бизнеса</h2>
      <div className="public-grid">{solutions.map(item=><article className="public-card" key={item.title}>
        <span className="public-icon"><Icon name={item.icon}/></span><h3>{item.title}</h3><p>{item.body}</p>
      </article>)}</div>
    </section>
    <aside className="public-next"><p>В демо можно пройти путь от первого сообщения до передачи заявки сотруднику на синтетических данных.</p>
      <PublicAction href="/resources#demo" primary>Как открыть демо</PublicAction></aside>
  </PublicPage>;
}
