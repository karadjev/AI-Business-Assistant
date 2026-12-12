import Link from "next/link";
import {EmptyState, PageIntro} from "@/components/ProductUI";
import {Workshop} from "@/components/Workshop";
import {organizations} from "@/lib/session";

export default async function Page({searchParams}: {searchParams: Promise<{org?: string}>}) {
  const {org} = await searchParams;
  const owned = (await organizations()).filter(item => item.role === "owner" && !item.is_test);
  const active = org ? owned.find(item => item.id === org) : owned[0];

  return <main id="main" tabIndex={-1}>
    <PageIntro title="Заявки автосервиса" description="Здесь владелец видит обращения клиентов своего автосервиса."/>
    {!!owned.length && (owned.length > 1 || !active) && <nav className="section-tabs" aria-label="Рабочая организация">
      {owned.map(item => <Link prefetch={false} key={item.id} href={`?org=${item.id}`} aria-current={item.id === active?.id ? "page" : undefined}>{item.name}</Link>)}
    </nav>}
    {active ? <Workshop key={active.id} org={active.id} name={active.name} timezone={active.timezone}/>
      : owned.length ? <EmptyState title="Выберите рабочую организацию">Заявки появятся после выбора организации из списка выше.</EmptyState>
      : <EmptyState title="Рабочая организация недоступна" href="/dashboard/organizations" action="Мои организации">Для просмотра заявок нужны права владельца рабочей организации. Тестовые магазины здесь не отображаются.</EmptyState>}

  </main>;
}
