import {WhatsAppSafety} from "@/components/WhatsAppSafety";
import Link from "next/link";
import {organizations,request} from "@/lib/session";
import {WhatsAppIntegration} from "@/components/WhatsAppIntegration";
import {EmptyState, PageIntro} from "@/components/ProductUI";

export default async function Page({searchParams}:{searchParams:Promise<{org?:string}>}) {
  const {org: selected}=await searchParams;
  const list=await organizations();
  const org=selected ? list.find(item=>item.id===selected) : list[0];
  const response=org?.is_test ? await request(`organizations/${org.id}/integrations/whatsapp`) : null;
  const state=response?.ok ? await response.json() : null;
  return <main className="channel-workspace" id="main" tabIndex={-1}>
    <PageIntro eyebrow="Каналы связи · тестовый режим" title="WhatsApp" description={org?.is_test ? org.name : "Проверьте обработку обращений в WhatsApp на тестовых данных."}/>
    {!org?.is_test ? <EmptyState title="Выберите тестовую организацию" href="/dashboard/organizations" action="Мои организации">Настройки для проверки WhatsApp доступны в тестовых магазинах.</EmptyState>
      : response && state ? <>
        <WhatsAppIntegration key={org.id+JSON.stringify(state)} org={org} state={state}/>
        {org.role==="owner"&&<details className="panel channel-details"><summary>Бюджет, шаблоны и проверка подключения</summary><WhatsAppSafety key={org.id} org={org.id}/></details>}
        <div className="page-actions"><Link className="button secondary" prefetch={false} href={`/dashboard/conversations?org=${org.id}&channel=whatsapp`}>Диалоги WhatsApp</Link></div>
      </> : <section className="panel" role="alert"><h2>Состояние WhatsApp недоступно</h2><p>{(await response?.json())?.error?.message??"Повторите попытку через несколько секунд."}</p></section>}
  </main>;
}
