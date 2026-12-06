"use client";

import Link from "next/link";
import {useEffect, useState} from "react";

type View = {
  questions: {id: string; question: string}[];
  inquiries: {conversation_id: string; consented_at: string}[];
};
type Offer = {conversation: string; offer: string; answer: string};

export function InstallmentDemo({org, owner}: {org: string; owner: boolean}) {
  const path = `/api/v1/organizations/${org}/installment-demo`;
  const [view, setView] = useState<View>();
  const [entry, setEntry] = useState("");
  const [offer, setOffer] = useState<Offer>();
  const [consent, setConsent] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    fetch(path, {cache: "no-store", signal: controller.signal}).then(async response => {
      if (!response.ok) throw new Error();
      setView(await response.json());
    }).catch(() => {
      if (!controller.signal.aborted) setError("Сценарий недоступен. Проверьте тестовую организацию и права.");
    });
    return () => controller.abort();
  }, [path]);

  async function command(action: string, fields: Record<string, string | boolean>) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const csrf = document.cookie.split("; ").find(item => item.startsWith("aba_csrf="))?.slice(9) ?? "";
      const response = await fetch(path, {
        method: "POST",
        headers: {"Content-Type": "application/json", "X-CSRF-Token": csrf},
        body: JSON.stringify({action, ...fields}),
      });
      const result = await response.json();
      if (!response.ok) throw new Error(result.error?.message ?? "Действие не выполнено");
      if (action === "preview") {
        setOffer(result);
      } else {
        const updated = await fetch(path, {cache: "no-store"});
        if (updated.ok) setView(await updated.json());
        setOffer(undefined);
        setNotice(action === "consent" ? "Синтетическое обращение передано сотруднику." : "Обращение удалено, содержимое тестового диалога очищено.");
      }
      setConsent(false);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "Действие не выполнено");
    } finally {
      setBusy(false);
    }
  }

  return <section className="panel" aria-labelledby="installment-title">
    <h2 id="installment-title">Предварительные обращения · SYNTHETIC / MOCK</h2>
    <p>Показ использует вымышленные ответы из утверждённой базы. Клиентские данные и условия финансирования не запрашиваются.</p>
    {error && <p role="alert">{error}</p>}
    {notice && <p role="status">{notice}</p>}
    {!view && !error && <p role="status">Загрузка обращений…</p>}
    {view && owner && view.questions.length === 0 && <p>Утвердите тестовый вопрос в настройках базы знаний в категории <code>installment_demo</code>.</p>}
    {view && owner && view.questions.length > 0 && <>
      <label>Тестовый вопрос
        <select value={entry} onChange={event => {
          setEntry(event.target.value);
          setOffer(undefined);
          setConsent(false);
        }}>
          <option value="">Выберите вопрос</option>
          {view.questions.map(item => <option key={item.id} value={item.id}>{item.question}</option>)}
        </select>
      </label>
      <button type="button" disabled={busy || !entry || !!offer} onClick={() =>
        void command("preview", {entry, conversation: crypto.randomUUID()})}>Задать вопрос от имени тестового клиента</button>
    </>}
    {offer && <section aria-label="Ответ агента и согласие">
      <p>{offer.answer}</p>
      <label><input type="checkbox" checked={consent} onChange={event => setConsent(event.target.checked)}/>
        Тестовый клиент явно согласен передать обращение сотруднику</label>
      <button type="button" disabled={busy || !consent} onClick={() => void command("consent",
        {conversation: offer.conversation, offer: offer.offer, accepted: consent})}>Передать обращение</button>
      <button type="button" disabled={busy} onClick={() =>
        void command("delete", {conversation: offer.conversation})}>Удалить тестовый диалог</button>
    </section>}
    {view?.inquiries.length === 0 && <p>Подтверждённых обращений пока нет.</p>}
    {view && view.inquiries.length > 0 && <ul>{view.inquiries.map(item => <li key={item.conversation_id}>
      <Link href={`/dashboard/conversations?org=${org}&chat=${item.conversation_id}`}>Открыть диалог сотрудника</Link>
      {" · "}<time dateTime={item.consented_at}>{new Date(item.consented_at).toLocaleString("ru-RU")}</time>
      {owner && <button type="button" disabled={busy} onClick={() =>
        void command("delete", {conversation: item.conversation_id})}>Удалить обращение</button>}
    </li>)}</ul>}
  </section>;
}
