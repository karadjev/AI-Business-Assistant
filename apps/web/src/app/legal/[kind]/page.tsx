import {notFound} from "next/navigation";
import {apiBaseURL} from "@/lib/config";
import {templates,type LegalKind} from "@/lib/legal";
export default async function Document({params,searchParams}:{params:Promise<{kind:string}>,searchParams:Promise<{v?:string}>}){
 const {kind}=await params;
 if(!Object.hasOwn(templates,kind))notFound();
 const {v}=await searchParams;
 const [title,draft]=templates[kind as LegalKind];
 const response=await fetch(apiBaseURL()+"/api/v1/legal/"+kind+(v?"?v="+encodeURIComponent(v):""),{cache:"no-store",redirect:"error",signal:AbortSignal.timeout(4000)});
 if(!response.ok&&response.status!==404)throw new Error("Документ временно недоступен");
 const reviewMode=process.env.ABA_PUBLIC_REVIEW_MODE==="true";
 if((v||reviewMode)&&response.status===404)notFound();
 const doc=response.ok?await response.json():null;
 return <main className="public-card legal-document" id="main"><h1>{title}</h1>{doc?<><p>Редакция {doc.version} · дата вступления {new Date(doc.effective).toLocaleDateString("ru-RU",{timeZone:"Europe/Moscow"})}</p>
 <p>{doc.operator} · {doc.proprietor} · ИНН {doc.inn} {doc.ogrnip ? " · ОГРНИП " + doc.ogrnip : doc.seller_status === "self_employed" ? " · Самозанятый" : null}</p><p>{doc.address} · {doc.contact} · {doc.privacy_contact}</p></>:<strong>Черновик для юридической проверки. Документ не действует.</strong>}
 <article style={{whiteSpace:"pre-wrap"}}>{doc?.text??draft}</article></main>;
}
