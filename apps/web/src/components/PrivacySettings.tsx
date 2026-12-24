"use client";
import {useRouter} from "next/navigation";
import {useState} from "react";
import {csrf} from "./IdentityForm";
import {templates,type LegalKind} from "@/lib/legal";
type Receipt={kind:LegalKind;version:string;accepted:boolean;time:string;scope:string};
const requests={access:"Доступ к данным",correction:"Исправление данных",deletion:"Удаление аккаунта и данных"};
const status:Record<string,string>={received:"Получен",review:"На проверке",resolved:"Рассмотрен",declined:"Отклонён"};
export function PrivacySettings({state,org}:{state:{version:string|null;events:Receipt[];requests:{id:string;kind:keyof typeof requests;status:string}[]},org?:string}){
 const router=useRouter();const [busy,setBusy]=useState(false);const [message,setMessage]=useState("");
 async function send(body:Record<string,unknown>){setBusy(true);try{
 const r=await fetch("/api/v1/auth/privacy",{method:"POST",headers:{"Content-Type":"application/json","X-CSRF-Token":csrf()},body:JSON.stringify(body)});
 if(!r.ok)throw Error((await r.json()).error.message);setMessage("Действие зарегистрировано.");router.refresh();
 }catch(e){setMessage(e instanceof Error?e.message:"Не удалось сохранить")}finally{setBusy(false)}}
 return <section className="panel privacy-settings"><h2>Документы и конфиденциальность</h2><ul>{Object.entries(templates).map(([k,[name]])=><li key={k}><a href={"/legal/"+k}>{name}</a></li>)}</ul>
 {(["terms","consent","marketing","dpa"] as const).map(kind=>{
 const scope=kind==="dpa"?org:"";if(scope===undefined)return null;
 const last=state.events.find(e=>e.kind===kind&&e.scope===scope);
 const current=!!last?.accepted&&last.version===state.version;
 return <div key={kind}>{state.version&&!current&&<button disabled={busy} onClick={()=>send({kind,scope,version:state.version,accepted:true})}>Принять · {templates[kind][0]}</button>}
 {last?.accepted&&(kind==="marketing"||kind==="consent")&&<button disabled={busy} onClick={()=>send({kind,version:last.version,accepted:false})}>Отозвать · {templates[kind][0]}</button>}</div>})}
 <h3>Запрос о моих данных</h3><p>Оператор проверяет запрос до выполнения. Данные организации требуют отдельной проверки полномочий.</p>
 {Object.entries(requests).map(([kind,title])=><button key={kind} disabled={busy} onClick={()=>send({kind})}>{title}</button>)}
 <ul>{state.requests.map(r=><li key={r.id}>{requests[r.kind]} · {status[r.status]} · {r.id}</li>)}</ul>
 <details><summary>История подтверждений</summary><ul>{state.events.map((e,i)=><li key={i}><a href={"/legal/"+e.kind+"?v="+encodeURIComponent(e.version)}>{templates[e.kind][0]} · {e.version}</a> · {e.accepted?"Принято":"Отозвано"} · {new Date(e.time).toLocaleString("ru-RU")}</li>)}</ul></details><p role="status">{message}</p></section>
}
