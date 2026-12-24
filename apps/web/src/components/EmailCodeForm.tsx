"use client";

import Link from "next/link";
import {useRouter} from "next/navigation";
import {useEffect, useRef, useState, type FormEvent} from "react";

export type RegistrationOptions = {
  email_code_enabled:boolean;
  legal:{consent_required?:boolean;version:string;terms:string;privacy:string};
};

export function EmailCodeForm({options}: {options:RegistrationOptions}) {
  const router = useRouter();
  const [email, setEmail] = useState("");
  const [challenge, setChallenge] = useState("");
  const [factor,setFactor]=useState("");
  const [needsFactor,setNeedsFactor]=useState(false);
  const [code, setCode] = useState("");
  const [consent,setConsent]=useState(false);
  const [needsTerms,setNeedsTerms]=useState(false);
  const [terms, setTerms] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [seconds, setSeconds] = useState(0);
  const running = useRef(false);
  const emailInput = useRef<HTMLInputElement>(null);
  const codeInput = useRef<HTMLInputElement>(null);
  const resendAt = useRef(0);

  useEffect(() => { if (challenge) codeInput.current?.focus(); }, [challenge]);
  useEffect(() => {
    if (!challenge) return;
    const update = () => setSeconds(Math.max(0, Math.ceil((resendAt.current - Date.now()) / 1000)));
    const timer = window.setInterval(update, 1000);
    return () => window.clearInterval(timer);
  }, [challenge]);

  async function send(verify:boolean) {
    if (running.current) return;
    running.current = true;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const response = await fetch("/api/v1/auth/email-code" + (verify ? "/verify" : ""), {
        method:"POST", headers:{"Content-Type":"application/json"},
        body:JSON.stringify(verify ? {email,challenge,code,factor:factor.trim(),legal_version:terms ? options.legal.version : ""} : {email,consent_version:consent ? options.legal.version : ""}),
        signal:AbortSignal.timeout(10000),
      });
      const result = await response.json();
      if (!response.ok) {
        if(result.error?.code==="MFA_REQUIRED")setNeedsFactor(true);
        if(result.error?.code==="LEGAL_ACCEPTANCE_REQUIRED")setNeedsTerms(true);
        setError(result.error?.message ?? "Не удалось выполнить действие. Повторите попытку.");
        return;
      }
      if (verify) {
        router.replace("/dashboard");
        router.refresh();
        return;
      }
      const retry = result.retry_after ?? 60;
      resendAt.current = Date.now() + retry * 1000;
      setSeconds(retry);
      setCode("");setFactor("");setNeedsFactor(false);
      setChallenge(result.challenge);
      setNotice("Если вход доступен, код придёт на почту. Проверьте также папку «Спам».");
    } catch {
      setError("Сервер не ответил. Повторите попытку.");
    } finally {
      running.current = false;
      setBusy(false);
    }
  }

  function submit(event:FormEvent<HTMLFormElement>) {
    event.preventDefault();
    void send(Boolean(challenge));
  }

  return <>
    {options.email_code_enabled ? <form className="identity-form" onSubmit={submit} aria-busy={busy}>
      {challenge ? <>
        <p>Введите код из письма на <strong>{email}</strong>.</p>
        <label>Код из письма
          <input ref={codeInput} name="code" autoComplete="one-time-code" inputMode="numeric"
            pattern="[0-9]{6}" maxLength={6} required value={code}
            onChange={event => setCode(event.target.value.replace(/\D/g,"").slice(0,6))}
            onPaste={event => {
              const digits = event.clipboardData.getData("text").replace(/\D/g,"");
              if (digits.length === 6) { event.preventDefault(); setCode(digits); }
            }}/>
        </label>
        {needsFactor&&<label>Код приложения или резервный код
          <input autoComplete="off" maxLength={43} required value={factor} autoFocus onChange={event=>setFactor(event.target.value)}/>
        </label>}
        {needsTerms && options.legal.version && <div>
          <label><input type="checkbox" checked={terms} onChange={event => setTerms(event.target.checked)}/> Принимаю пользовательское соглашение для создания аккаунта</label>
          <div className="auth-link-list"><a href={options.legal.terms} target="_blank" rel="noreferrer">Условия использования</a>
            <a href={options.legal.privacy} target="_blank" rel="noreferrer">Политика конфиденциальности</a></div>
        </div>}
      </> : <label>Email
        <input ref={emailInput} name="email" type="email" autoComplete="email" maxLength={254}
          spellCheck={false} value={email} onChange={event => setEmail(event.target.value)} required/>
      </label>}
      {!challenge && <div><p>{options.legal.version?"Для нового аккаунта ознакомьтесь с документами.":"Доступен вход для существующих пользователей. Регистрация временно закрыта."}</p>
        <a href="/legal/terms" target="_blank" rel="noreferrer">Пользовательское соглашение</a> · <a href="/legal/privacy" target="_blank" rel="noreferrer">Политика обработки данных</a>
        {options.legal.consent_required&&<label><input type="checkbox" checked={consent} onChange={event=>setConsent(event.target.checked)}/>Для регистрации даю <a href={"/legal/consent?v="+options.legal.version} target="_blank" rel="noreferrer">согласие на обработку данных</a></label>}
      </div>}
      {error && <p role="alert" className="form-error">{error}</p>}
      {notice && <p role="status">{notice}</p>}
      <button className="primary" disabled={busy}>{busy ? "Подождите…" : challenge ? "Подтвердить код" : "Получить код"}</button>
      {challenge && <div className="auth-outcome-actions">
        <button type="button" disabled={busy || seconds > 0} onClick={() => void send(false)}>
          {seconds ? `Отправить повторно через ${seconds} с` : "Отправить повторно"}
        </button>
        <button type="button" disabled={busy} onClick={() => {
          setChallenge(""); setCode("");setFactor("");setNeedsFactor(false); setError(""); setNotice(""); setTerms(false);setNeedsTerms(false);setConsent(false);
          requestAnimationFrame(() => emailInput.current?.focus());
        }}>Изменить email</button>
      </div>}
    </form> : <p role="status">Вход по коду временно недоступен.</p>}
    <p className="auth-link"><Link prefetch={false} href="/login?method=password">Войти по паролю</Link></p>
  </>;
}
