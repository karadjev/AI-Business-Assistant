"use client";

import {useState,type FormEvent} from "react";
import Link from "next/link";
import {csrf} from "./IdentityForm";

export function AccountMFA({enabled}:{enabled:boolean}){
  const [key,setKey]=useState("");
  const [codes,setCodes]=useState<string[]>([]);
  const [error,setError]=useState("");
  const [busy,setBusy]=useState(false);

  async function submit(event:FormEvent<HTMLFormElement>){
    event.preventDefault();
    if(busy)return;
    const code=String(new FormData(event.currentTarget).get("code")??"");
    setBusy(true);
    setError("");
    try{
      const response=await fetch("/api/v1/auth/mfa",{method:"POST",headers:{"Content-Type":"application/json","X-CSRF-Token":csrf()},body:JSON.stringify({code}),signal:AbortSignal.timeout(8000)});
      const result=await response.json();
      if(!response.ok){setError(result.error?.message??"Настройка временно недоступна.");return;}
      setKey(result.key??"");
      setCodes(result.recovery_codes??[]);
    }catch{setError("Настройка временно недоступна.");}
    finally{setBusy(false);}
  }

  return <section className="panel" aria-labelledby="account-mfa">
    <h2 id="account-mfa">Двухфакторная защита</h2>
    {codes.length>0?<><p role="status">Защита включена, прежние сеансы завершены. Сохраните одноразовые резервные коды в менеджере паролей. Они показаны один раз.</p>
      <ul>{codes.map(code=><li key={code}><code style={{overflowWrap:"anywhere"}}>{code}</code></li>)}</ul><Link href="/login">Войти снова</Link></>:enabled?<p>Подключена.</p>:<form className="identity-form" onSubmit={submit}>
      {key&&<><p>Добавьте ключ в приложение-аутентификатор. Формат TOTP, 6 цифр, период 30 секунд.</p><code style={{overflowWrap:"anywhere"}}>{key}</code>
        <label>Код приложения<input name="code" autoComplete="one-time-code" inputMode="numeric" pattern="[0-9]{6}" maxLength={6} required/></label></>}
      <button disabled={busy}>{key?"Подтвердить и завершить сеансы":"Начать настройку"}</button>
    </form>}
    {error&&<p role="alert">{error}</p>}
  </section>;
}
