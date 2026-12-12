import {PublicAction, PublicPage} from "@/components/PublicPage";
import {publicMetadata} from "@/lib/public-site";

const title = "Ресурсы";
const description = "Руководство по началу работы, тестовым интеграциям, AI-агентам и подпискам.";
export const metadata = publicMetadata("/resources", title, description);

const integrations = [
  ["Telegram", "Откройте настройки Telegram тестовой организации, подключите тестового бота и сохраните тестовое событие."],
  ["WhatsApp", "Откройте настройки WhatsApp, сохраните тестовую конфигурацию и включите тестовую отправку для сценария демонстрации."],
  ["Instagram", "Откройте карточку Instagram в кабинете. Тестовые возможности и состояние подключения отображаются в настройках."],
] as const;

export default function Resources() {
  return <PublicPage title={title} description={description}>
    <section id="start" className="public-section" aria-labelledby="start-title">
      <h2 id="start-title">Начало работы</h2>
      <ol className="public-steps">
        <li><strong>Создайте аккаунт</strong><p>Зарегистрируйтесь, подтвердите адрес почты и войдите.</p></li>
        <li><strong>Настройте организацию</strong><p>Укажите отрасль и добавьте товары или услуги.</p></li>
        <li><strong>Проверьте задачи агентов</strong><p>Выберите агента и проверьте доступные поручения и согласования.</p></li>
      </ol>
      <PublicAction href="/register" primary>Зарегистрироваться</PublicAction>
    </section>
    <section id="integrations" className="public-section" aria-labelledby="integrations-title">
      <h2 id="integrations-title">Тестовые интеграции</h2>
      <div className="public-grid">{integrations.map(([name,body])=><article className="public-card" key={name}><h3>{name}</h3><p>{body}</p></article>)}</div>
      <p>Для рабочих подключений действуют отдельные условия и разрешения. Проверяйте доступность в кабинете организации.</p>
    </section>
    <section id="demo" className="public-section" aria-labelledby="demo-title">
      <h2 id="demo-title">Как открыть демо</h2>
      <p>Войдите и выберите доступную тестовую организацию. Демо показывает путь от сообщения до подтверждения заявки сотрудником. Сценарий использует синтетические данные.</p>
      <PublicAction href="/dashboard/demo">Открыть демо в кабинете</PublicAction>
    </section>
    <section className="public-section" aria-labelledby="faq-title">
      <h2 id="faq-title">Частые вопросы</h2>
      <div className="public-faq">
        <details><summary>Когда сотрудник должен подтвердить действие AI?</summary><p>Поручения с согласованием поступают в кабинет. Сотрудник проверяет параметры перед выполнением.</p></details>
        <details><summary>Откуда агент берёт данные для ответа?</summary><p>Агент использует доступные ему данные организации: каталог, историю диалога и утверждённые сведения. При отсутствии точного ответа он может уточнить детали или передать обращение.</p></details>
        <details id="billing" open><summary>Где посмотреть условия подписки?</summary><p>Условия, доступные агенты и лимиты видны владельцу в кабинете организации. Оплата тестового счёта имитируется в изолированном контуре.</p></details>
      </div>
    </section>
    <aside className="public-next"><p>Если кабинет недоступен, проверьте состояние системы. С вопросами о доступе к организации обратитесь к её владельцу.</p>
      <PublicAction href="/status">Состояние системы</PublicAction></aside>
  </PublicPage>;
}
