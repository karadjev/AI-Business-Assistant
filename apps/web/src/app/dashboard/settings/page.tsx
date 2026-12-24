import {AccountMFA} from "@/components/AccountMFA";
import {PrivacySettings} from "@/components/PrivacySettings";
import Link from "next/link";
import {organizations,request,requireUser} from "@/lib/session";
import {KnowledgeBase} from "@/components/KnowledgeBase";
import {IdentityForm} from "@/components/IdentityForm";
import {Icon, PageIntro} from "@/components/ProductUI";
import type {PlanState} from "@/components/CommercialPlan";
import {ThemeSwitch} from "@/components/ThemeSwitch";

export const metadata = {title:"Настройки"};

export default async function Settings({searchParams}:{searchParams:Promise<{org?:string}>}) {
  const [list,user,{org:id}] = await Promise.all([organizations(),requireUser(),searchParams]);
  const active = list.find(o=>o.id===id) ?? (id ? undefined : list[0]);
  const scope = active ? `?org=${active.id}` : "";
  const subscription = active?.role === "owner" ? await request(`organizations/${active.id}/commercial`)
    .then(async response => response.ok ? await response.json() as PlanState : null).catch(() => null) : null;
  const privacy=await request("auth/privacy").then(async r=>r.ok?await r.json():null).catch(()=>null);
  const mfa = await request("auth/mfa").then(async r=>r.ok ? await r.json() as {enabled:boolean} : null).catch(()=>null);
  const initials = user.display_name.trim().split(/\s+/).slice(0,2).map(word=>word[0]?.toUpperCase()).join("");
  return <main id="main" tabIndex={-1} className="approved-settings">
    <PageIntro title="Настройки" description="Управление аккаунтом, компанией и параметрами системы."/>
    <nav className="approved-settings-tabs" aria-label="Разделы настроек">
      <a href="#account" aria-current="location"><Icon name="user"/>Аккаунт</a>
      <a href="#company"><Icon name="home"/>Компания</a>
      <a href="#preferences"><Icon name="settings"/>Параметры</a>
      {active?.role === "owner" && <a href="#plans"><Icon name="finance"/>Тарифы</a>}
      <Link prefetch={false} href={`/dashboard/integrations${scope}`}><Icon name="layers"/>Интеграции</Link>
    </nav>
    <div className="approved-settings-grid">
      <section id="account" className="panel">
        <div className="approved-settings-heading"><Icon name="user"/><div><h2>Профиль</h2><p>Данные текущего аккаунта</p></div></div>
        <div className="approved-account"><span className="profile-avatar" aria-hidden="true">{initials || "AI"}</span><div><strong>{user.display_name}</strong><p>{user.email}</p></div></div>
        <p><Link prefetch={false} href="/forgot-password">Восстановить пароль</Link></p>
      </section>
      <section id="preferences" className="panel">
        <div className="approved-settings-heading"><Icon name="settings"/><div><h2>Параметры системы</h2><p>Настройте отображение кабинета.</p></div></div>
        <dl className="approved-preferences"><div><dt>Язык интерфейса</dt><dd>Русский</dd></div><div><dt>Тема оформления</dt><dd><ThemeSwitch/></dd></div></dl>
      </section>
      {active?.role === "owner" && <section id="plans" className="approved-plan-area">
        <h2>Тарифные планы</h2><p>Действующие условия вашей организации.</p>
        {subscription ? <div className="approved-plan-grid">{subscription.plans.map(plan=><article key={plan.code} className={`panel${plan.code===subscription.subscription.plan_code ? " current-plan" : ""}`}>
          <h3>{plan.name}</h3>
          {plan.code===subscription.subscription.plan_code && <p>{subscription.subscription.status==="active" ? "Активная подписка" : "Подписка приостановлена"}</p>}
          <Link prefetch={false} className="button secondary" href={`/dashboard/team${scope}#subscription`}>Условия подписки <Icon name="arrow"/></Link>
        </article>)}</div> : <p className="panel">Сведения о подписке недоступны.</p>}
      </section>}
      <section id="company" className="panel workspace-settings-form" aria-label="Основные параметры">
        <div className="approved-settings-heading"><Icon name="home"/><div><h2>Компания</h2><p>{active?.name ?? "Выберите организацию"}</p></div></div>
        {!active ? <Link prefetch={false} href="/dashboard/organizations">Выбрать организацию</Link> : active.role==="owner"
          ? <IdentityForm key={active.id} kind="settings" organization={active}/> : <p>Изменение настроек доступно только владельцу.</p>}
      </section>
      <section className="panel">
        <div className="approved-settings-heading"><Icon name="shield"/><div><h2>Рабочее пространство</h2><p>Подключения и доступ</p></div></div>
        <nav className="approved-settings-links" aria-label="Рабочие подключения">
          {active && <><Link prefetch={false} href={`/dashboard/onboarding${scope}`}>Первоначальная настройка</Link><Link prefetch={false} href={`/dashboard/integrations${scope}`}>Каналы связи</Link><Link prefetch={false} href={`/dashboard/ai-settings${scope}`}>AI-ассистент</Link><Link prefetch={false} href={`/dashboard/catalog${scope}`}>Правила каталога</Link>{active.role==="owner"&&<Link prefetch={false} href={`/dashboard/team${scope}`}>Сотрудники и ресурсы</Link>}</>}
          <Link prefetch={false} href="/dashboard/team/join">Принять приглашение в организацию</Link>
        </nav>
      </section>
    </div>
    {mfa&&<AccountMFA enabled={mfa.enabled}/>}
    {privacy?<PrivacySettings state={privacy} org={active?.role==="owner"?active.id:undefined}/>:<p>Настройки конфиденциальности временно недоступны.</p>}
    {active?.role==="owner" && <KnowledgeBase key={active.id} org={active.id}/>}
  </main>;
}
