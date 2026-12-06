import Link from "next/link";
import {InstallmentDemo} from "@/components/InstallmentDemo";
import {organizations} from "@/lib/session";

export default async function Page({searchParams}: {searchParams: Promise<{org?: string}>}) {
  const {org: id} = await searchParams;
  const org = (await organizations()).find(item => item.id === id && item.is_test && item.can_manage_orders);
  return <main id="main" tabIndex={-1}>
    <h1>Тестовый сценарий передачи обращения</h1>
    {org ? <InstallmentDemo key={org.id} org={org.id} owner={org.role === "owner"}/>
      : <p>Выберите тестовую организацию с доступом к обращениям. <Link href="/dashboard/organizations">Организации</Link></p>}
  </main>;
}
