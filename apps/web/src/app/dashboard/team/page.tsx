import Link from "next/link";
import {isMarketplace} from "@/lib/subscriptions";
import {organizations,request} from "@/lib/session";
import {PageIntro} from "@/components/ProductUI";
import {AgentMarketplace} from "@/components/AgentMarketplace";
import {CommercialPlan} from "@/components/CommercialPlan";
import {OrganizationTeam} from "@/components/OrganizationTeam";

export default async function Page({searchParams}:{searchParams:Promise<{org?:string}>}) {
 const id=(await searchParams).org;
 const list=await organizations();
 const owned=list.filter(item=>item.role==="owner");
 const org=id?owned.find(item=>item.id===id):owned[0];
 if(!org||org.role!=="owner")return <main id="main" tabIndex={-1} className="team-workspace"><PageIntro title="Сотрудники и ресурсы"/><p>Выберите организацию, где у вас есть права владельца.</p><Link href="/dashboard/organizations">Организации</Link></main>;
 const path=`organizations/${org.id}`;
 const [team,usage,commercial,marketplace,billing]=await Promise.all([request(path+"/team"),request(path+"/workspace-usage"),request(path+"/commercial"),request(path+"/agent-marketplace"),request(path+"/agent-billing")]);
 const plans: unknown = marketplace.ok ? await marketplace.json().catch(() => null) : null;
 const usageData=usage.ok?await usage.json():null;
 return <main id="main" tabIndex={-1} className="team-workspace"><PageIntro title="Сотрудники и ресурсы"/>
  {owned.length>1&&<nav aria-label="Организация для подписки" className="subscription-actions">{owned.map(item=><Link className="button secondary" key={item.id} aria-current={item.id===org.id?"page":undefined} href={`/dashboard/team?org=${item.id}#agent-subscription`}>{item.name}</Link>)}</nav>}
  {isMarketplace(plans)?<AgentMarketplace key={org.id} org={org.id} marketplace={plans} billing={billing?.ok?await billing.json():null}/>:<p role="alert">Маркетплейс временно недоступен.</p>}
  {team.ok&&usageData?<OrganizationTeam key={org.id} org={org.id} team={await team.json()} usage={usageData}/>:<p role="alert">Не удалось загрузить данные организации.</p>}
  <div id="subscription">{commercial.ok?<CommercialPlan key={org.id} org={org.id} state={await commercial.json()} legacyStaffLimit={usageData?.staff_limit}/>:<p role="alert">Тариф и лимиты временно недоступны.</p>}</div>
 </main>;
}
