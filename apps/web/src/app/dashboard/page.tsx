import {SmartOnboarding, type OnboardingDraft} from "@/components/SmartOnboarding";
import {isMarketplace} from "@/lib/subscriptions";
import {publicPlans} from "@/lib/public-plans";
import {PendingSubscriptionLink} from "@/components/SubscriptionPicker";
import Link from "next/link";
import {organizations, request} from "@/lib/session";
import type {AIState} from "@/components/AISettings";
import type {Conversation, Order} from "@/lib/workflows";
import {money} from "@/lib/catalog";
import {PageIntro, MetricCard, EmptyState, Icon, StatusBadge} from "@/components/ProductUI";
import {workshopOverview} from "@/lib/workshop-overview";
import {DashboardActivity, type DashboardAgent, type DashboardTask} from "@/components/DashboardActivity";
import {ReloadSection} from "@/components/ReloadSection";

export const metadata = {title:"Главная"};
type Health = {health_score:number|null;metrics:{review:number;missing_price:number;incomplete:number;import_errors:number;products:number}};
type Setup = {status:string;catalog_count:number};
const setupLabels:Record<string,string> = {NOT_STARTED:"Начало настройки",DRAFT:"Начало настройки",PROFILE_READY:"Данные магазина заполнены",CATALOG_READY:"Каталог подготовлен",CHANNELS_PENDING:"Подготовьте каналы",READY_FOR_REVIEW:"Готов к проверке"};

export default async function Dashboard({searchParams}:{searchParams:Promise<{org?:string}>}) {
  const list = await organizations(), selected = (await searchParams).org;
  const active = list.find(o => o.id === selected) ?? (selected ? undefined : list[0]);
  const draft = !selected || active ? await request("auth/onboarding").then(async r => r.ok ? await r.json() as OnboardingDraft : null).catch(() => null) : null;
  const guestPlans = !active && !selected ? await publicPlans() : null;
  if (!active) return <main id="main" tabIndex={-1}><PageIntro title={selected ? "Магазин недоступен" : "Начнём с вашей организации"}/>{!selected && <PendingSubscriptionLink marketplace={guestPlans ?? undefined}/>}{draft && !selected && <SmartOnboarding initial={draft}/>}<EmptyState title={selected ? "Выберите доступный магазин" : "Создайте первую организацию"} href={selected ? "/dashboard/organizations" : "/dashboard/organizations/new"} action={selected ? "Выбрать магазин" : "Создать организацию"}>{selected ? "Откройте магазин, к которому у вас есть доступ." : "Создать организацию можно в любое время."}</EmptyState></main>;
  const suffix = `?org=${active.id}`;
  const link = (path:string) => `/dashboard/${path}${suffix}`;
  const pendingLink = `${link("orders")}&status=pending_confirmation`;
  async function load<T>(path:string):Promise<T|null> {
    try {const r = await request(`organizations/${active!.id}/${path}`); return r.ok ? await r.json() : null;} catch {return null;}
  }
  const manages = active.is_test && active.can_manage_orders;
  const owner = active.role === "owner";
  const [state, health, pending, setup, workshop, conversations, team, agentTasks, marketplace, billing] = await Promise.all([
    manages ? load<AIState>("ai-settings") : null,
    owner ? load<Health>("catalog-control?page=1") : null,
    manages ? load<{items:Order[]}>("orders?status=pending_confirmation&page=1") : null,
    owner ? load<Setup>("onboarding") : null,
    owner && !active.is_test ? workshopOverview(active.id) : null,
    manages ? load<{items:Conversation[]}>("conversations") : null,
    owner && active.is_test ? load<{agents:DashboardAgent[]}>("agent-team") : null,
    owner && active.is_test ? load<{items:DashboardTask[]}>("agent-tasks") : null,
    owner ? load<unknown>("agent-marketplace") : null,
    owner ? load<{access_model:string;active_products:string[]}>("agent-billing") : null,
  ]);
  // Never substitute all orders or historical handoff events for current work.
  const waiting = pending?.items.filter(order => order.status === "pending_confirmation");
  const tasks = health ? [
    {n:health.metrics.import_errors,title:"Проверьте ошибки импорта",href:"onboarding",detail:"Открыть импорт"},
    {n:health.metrics.missing_price,title:"Укажите цены товаров",href:"catalog",detail:"Проверить цены"},
    {n:health.metrics.review,title:"Сверьте актуальность остатков",href:"catalog",detail:"Проверить каталог"},
    {n:health.metrics.incomplete,title:"Дополните карточки товаров",href:"catalog",detail:"Открыть каталог"},
  ].filter(task => task.n > 0) : [];
  const approvals = agentTasks?.items.filter(task => task.status === "waiting_approval").length ?? 0;
  const unavailable = (manages && (!state || !pending)) || (owner && !health) ||
    (owner && active.is_test && !agentTasks);
  const workshopPending = workshop ? workshop.approvals + workshop.marketing_pending : 0;
  const hasTasks = Boolean(waiting?.length || tasks.length || workshopPending || approvals);
  return <main id="main" tabIndex={-1} className="overview overview-polished">
    <div className="desktop-overview-intro"><PageIntro title="Главная"/></div>
    <div className="mobile-overview-intro"><PageIntro title="Добро пожаловать!"/></div>
    <section className="overview-welcome shop-context" aria-label="Текущий магазин">
      <div className="shop-context-copy"><div className="shop-context-meta"><StatusBadge>{active.is_test ? "Тестовый магазин" : "Обычный магазин"}</StatusBadge><span>{owner ? "Владелец" : active.can_manage_orders ? "Сотрудник" : "Просмотр"}</span></div><h2>{active.name}</h2><p>{active.is_test ? "Тестовые данные · реальные отправки отключены" : "Товары и обращения вашего магазина"}</p></div>
      <div className="shop-context-actions">{owner && active.is_test && <Link className="button secondary overview-profile" prefetch={false} href={`${link("onboarding")}&flow=business`}>Профиль бизнеса</Link>}{list.length > 1 && <details className="store-picker"><summary>Сменить магазин</summary><nav aria-label="Выбор магазина">{list.map(org => <Link prefetch={false} key={org.id} href={`/dashboard?org=${org.id}`} aria-current={org.id === active.id ? "page" : undefined}>{org.name}</Link>)}</nav></details>}<Link prefetch={false} className="button primary" href={manages ? pendingLink : link("products")}>{manages ? "Проверить заказы" : "Открыть товары"}</Link></div>
    </section>
    {(manages || (owner && active.is_test)) && <section className="overview-metrics approved-metrics desktop-overview-metrics" aria-label="Показатели организации">
      {manages && <><MetricCard title="Обращения" value={conversations?.items.length ?? "—"} caption="В загруженной выборке" href={link("conversations")} icon="chat"/>
      <MetricCard title="Активные диалоги" value={conversations?.items.filter(row=>row.status==="open").length ?? "—"} caption="Открытые в выборке" href={link("conversations")} icon="user"/></>}
      {owner && active.is_test && <><MetricCard title="Выполненные задачи" value={agentTasks?.items.filter(task=>task.status==="completed").length ?? "—"} caption="В загруженной выборке" href={link("command")} icon="check"/>
      <MetricCard title="Включённые агенты" value={team?.agents.filter(agent=>agent.enabled).length ?? "—"} caption="По настройкам команды" href={link("command")} icon="analytics"/></>}
    </section>}
    <section className="mobile-overview-metrics" aria-label="Сводка организации">
      {manages && <MetricCard title="Обращения" value={conversations?.items.length ?? "—"} caption="В выборке" href={link("conversations")} icon="chat"/>}
      {manages && <MetricCard title="Заказы и заявки" value={state?.orders ?? "—"} caption="Все статусы" href={link("orders")} icon="orders"/>}
      {manages && <MetricCard title="Активные диалоги" value={conversations?.items.filter(row=>row.status==="open").length ?? "—"} caption="В выборке" href={link("conversations")} icon="user"/>}
      {owner && active.is_test && <MetricCard title="Выполненные задачи" value={agentTasks?.items.filter(task=>task.status==="completed").length??"—"} caption="В выборке" href={link("command")} icon="check"/>}
      {workshop && <><MetricCard title="Заявки" value={workshop.requests} caption="Автосервис" href={link("workshop")} icon="orders"/>
        <MetricCard title="Клиенты" value={workshop.customers} caption="Автосервис" href={link("workshop")} icon="user"/></>}
      {!manages && <MetricCard title="Товары" value={health?.metrics.products ?? "—"} caption="В каталоге" href={link("products")} icon="catalog"/>}
    </section>
    <div className={manages ? "aba-brief" : "aba-overview"}>
    <section className={`task-panel priority-panel ${!hasTasks && !unavailable && manages ? "priority-empty" : ""}`} aria-labelledby="attention-title">
      <div className="section-heading"><h2 id="attention-title">Требуют внимания</h2>
        {approvals > 0 && <Link className="approval-link" prefetch={false} href={link("command")+"#agent-approvals"}>Согласования · {approvals}</Link>}
        {manages && <Link prefetch={false} href={pendingLink}>Заказы к подтверждению</Link>}</div>
      {waiting && waiting.length > 0 && <div className="pending-orders">{waiting.slice(0,3).map(order => <Link prefetch={false} className="pending-order" key={order.id} href={link(`orders/${order.id}`)}><span className="order-mini-icon"><Icon name="orders"/></span><span><strong>Заказ №{order.id.slice(0,8)}</strong><small>Ждёт вашего подтверждения</small></span><b>{order.total_amount===null ? "Сумма не согласована" : money(order.total_amount)}</b><span className="pending-order-action">Открыть заказ</span></Link>)}<p className="field-hint">В загруженном списке: {waiting.length}. {waiting.length > 3 ? "Показаны первые 3. " : ""}Товар резервируется только после подтверждения сотрудником.</p></div>}
      {workshopPending > 0 && <p><Link className="button secondary" href={link("workshop")+"#workshop-alerts"}>Проверить согласования · {workshopPending}</Link></p>}
      {tasks.length > 0 && <ul className="attention-tasks">{tasks.map(task => <li key={task.title}><span><strong>{task.title}</strong><span className="task-count">{task.n}</span></span><Link prefetch={false} href={link(task.href)}>{task.detail}</Link></li>)}</ul>}
      {unavailable && <div className="attention-error" role="status"><p>Не удалось загрузить данные. Список задач может быть неполным.</p><ReloadSection label="Повторить"/></div>}
      {!hasTasks && !unavailable && manages && <p className="calm-message"><Icon name="check"/>Новых задач нет.</p>}
      {!hasTasks && !unavailable && workshop && <p className="calm-message"><Icon name="check"/>Рабочих согласований нет.</p>}
      {!manages && !hasTasks && !workshop && !unavailable && <p className="field-hint">Проверьте каталог или откройте доступные поручения в Business Manager.</p>}
    </section>

    {(manages || (owner && active.is_test)) && <DashboardActivity showChannels={manages} showTeam={owner && active.is_test} conversations={conversations?.items??null} agents={team?.agents??null} tasks={agentTasks?.items??null} org={active.id}/>}
    </div>

    {owner && <PendingSubscriptionLink org={active.id} marketplace={isMarketplace(marketplace) ? marketplace : undefined}/>}
    {billing && (billing.access_model === "full_business" || billing.active_products?.length > 0) &&
      <p className="overview-profile"><Link href={`${link("team")}#agent-subscription`}>{billing.access_model === "full_business"
        ? "Активная подписка · Полный бизнес" : `Активные агенты по подписке · ${billing.active_products.length}`}</Link></p>}
    {draft && owner && <SmartOnboarding key={active.id} initial={draft} org={active}/>}
    <h2 className="overview-section-title">Что происходит в бизнесе</h2>
    {workshop && <section className="overview-metrics" aria-label="Сводка рабочего контура">
      <MetricCard title="Клиенты" value={workshop.customers} caption="Карточки клиентов автосервиса" href={link("workshop")} icon="chat"/>
      <MetricCard title="Заявки" value={workshop.requests} caption={`${workshop.completed} завершено`} href={link("workshop")} icon="orders"/>
      <MetricCard title="Свежие остатки" value={workshop.available_skus} caption="Активные позиции с подтверждённым наличием" href={link("inventory")} icon="catalog"/>
      <MetricCard title="Согласования" value={workshop.approvals + workshop.marketing_pending} caption="Действующие запросы и черновики" href={link("workshop")+"#workshop-alerts"} icon="check"/>
      <MetricCard title="Поступления" value={workshop.financial_count ? money(workshop.cash_minor) : "Нет данных"} caption="Подтверждённая оплата по учтённым заявкам" href={link("workshop")+"#workshop-finance"} icon="orders"/>
      <MetricCard title="Валовая прибыль" value={workshop.gross_minor == null ? "Нет данных" : money(workshop.gross_minor)} caption="Стоимость услуг за вычетом стоимости деталей по учтённым заявкам" href={link("workshop")+"#workshop-finance"} icon="orders"/>
    </section>}
    {!workshop && <section className="overview-metrics" aria-label="Состояние организации">
      {manages && <><MetricCard title="Все диалоги" value={state?.conversations ?? "Нет данных"} caption="Без ограничения по дате" action="Открыть диалоги" href={link("conversations")} icon="chat"/>
      <MetricCard title="Все заказы" value={state?.orders ?? "Нет данных"} caption="Все статусы · без ограничения по дате" action="Посмотреть заказы" href={link("orders")} icon="orders"/></>}
      <MetricCard title="Качество каталога" value={health?.health_score == null ? "Нет оценки" : `${health.health_score}/100`} caption="Текущие цены, наличие и карточки" action={owner ? "Проверить каталог" : "Открыть товары"} href={link(owner ? "catalog" : "products")} icon="catalog"/>
      {active.is_test && <MetricCard title="AI-ассистент" value={!state ? "Нет данных" : state.mode === "mock" ? "Симуляция" : "Проверить режим"} caption={!state ? "Текущий режим неизвестен" : state.settings.auto_enabled ? "Автоответы разрешены" : "Автоответы на паузе"} action="Настройки помощника" href={link("ai-settings")} icon="ai"/>}
    </section>}

    <section className="quick-actions" aria-labelledby="quick-actions-title">
      <h2 id="quick-actions-title"><Icon name="bolt"/>Быстрые действия</h2>
      <div>
        {manages && <Link prefetch={false} className="button secondary" href={link("conversations")}><Icon name="chat"/>Открыть диалоги</Link>}
        {owner && <><Link prefetch={false} className="button secondary" href={link("products/new")}><Icon name="plus"/>Добавить товар</Link>
          <Link prefetch={false} className="button secondary" href={link("team")}><Icon name="user"/>Сотрудники</Link>
          <Link prefetch={false} className="button secondary desktop-import-action" href={link("onboarding")}><Icon name="catalog"/>Импортировать товары</Link></>}
        <Link prefetch={false} className="button secondary" href={link("integrations")}><Icon name="layers"/>Проверить каналы</Link>
      </div>
    </section>
    {owner && setup && setup.status !== "ACTIVE" && <details className="setup-panel setup-disclosure"><summary>Продолжить настройку магазина <span>{setupLabels[setup.status] ?? "Проверьте готовность"}</span></summary><p>Текущее состояние получено из настроек магазина. Можно продолжить с любого шага.</p><ol className="next-actions">{[["onboarding","Данные магазина"],["products","Товары и цены"],["command","Business Manager"],["integrations","Каналы связи"],["onboarding","Проверка готовности"]].map(([path,title]) => <li key={title}><Link prefetch={false} href={link(path)}>{title}</Link></li>)}</ol></details>}
    <p className="overview-footnote">{active.is_test ? "Демонстрационный контур. Реальные сообщения не отправляются." : "Режим отправки проверяется отдельно в настройках каналов."} <Link prefetch={false} href={link("integrations")}>Состояние каналов связи</Link></p>
  </main>;
}
