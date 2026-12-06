"use client";

import {useEffect, useState, type FormEvent} from "react";

type Entry = {
  id: string;
  version: number;
  question: string;
  answer: string;
  category: string;
  status: "draft" | "approved" | "archived";
};
const statuses = {draft: "Черновик", approved: "Утверждено", archived: "Архив"};
const empty = {id: "", version: 0, question: "", answer: "", category: ""};

export function KnowledgeBase({org}: {org: string}) {
  const root = `/api/v1/organizations/${org}/knowledge`;
  const [entries, setEntries] = useState<Entry[]>([]);
  const [editing, setEditing] = useState(empty);
  const [ready, setReady] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    fetch(root, {cache: "no-store", signal: controller.signal})
      .then(async response => {
        if (!response.ok) throw new Error();
        setEntries(await response.json());
        setReady(true);
      })
      .catch(() => {
        if (!controller.signal.aborted) setError("Не удалось загрузить базу знаний. Обновите страницу.");
      });
    return () => controller.abort();
  }, [root]);

  async function change(action: string, entry: Partial<Entry>) {
    setBusy(true);
    setError("");
    try {
      const csrf = document.cookie.split("; ").find(item => item.startsWith("aba_csrf="))?.slice(9) ?? "";
      const response = await fetch(root, {
        method: "POST",
        headers: {"Content-Type": "application/json", "X-CSRF-Token": csrf},
        body: JSON.stringify({action, ...entry}),
      });
      const data = await response.json();
      if (!response.ok) throw new Error(data.error?.message ?? "Изменение не сохранено");
      setEntries(data);
      setEditing(empty);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "Изменение не сохранено");
    } finally {
      setBusy(false);
    }
  }

  function save(event: FormEvent) {
    event.preventDefault();
    void change("save", editing);
  }

  return <section className="panel" aria-labelledby="knowledge-heading">
    <h2 id="knowledge-heading">База знаний</h2>
    <p>Утверждённые ответы доступны агенту тестовой организации. Изменение ответа возвращает запись в черновик.</p>
    {error && <p role="alert">{error}</p>}
    {!ready && !error && <p role="status">Загрузка базы знаний…</p>}
    {ready && <>
      <form className="form" onSubmit={save}>
        <label>Категория <input value={editing.category} required maxLength={60}
          onChange={event => setEditing({...editing, category: event.target.value})}/></label>
        <label>Вопрос <input value={editing.question} required maxLength={300}
          onChange={event => setEditing({...editing, question: event.target.value})}/></label>
        <label>Ответ <textarea value={editing.answer} required maxLength={850}
          onChange={event => setEditing({...editing, answer: event.target.value})}/></label>
        <button type="submit" disabled={busy}>Сохранить черновик</button>
        {editing.id && <button type="button" disabled={busy} onClick={() => setEditing(empty)}>Отменить правку</button>}
      </form>
      {entries.length === 0 && <p>Записей пока нет.</p>}
      <ul>{entries.map(({id, version, question, answer, category, status}) => <li key={id}>
        <h3>{question}</h3>
        <p>{category} · {statuses[status]} · версия {version}</p>
        <p>{answer}</p>
        {status !== "archived" && <>
          <button type="button" disabled={busy} onClick={() => setEditing({id, version, question, answer, category})}>Редактировать</button>{" "}
          {status === "draft" && <button type="button" disabled={busy} onClick={() => void change("approve", {id, version})}>Утвердить</button>}{" "}
          <button type="button" disabled={busy} onClick={() => void change("archive", {id, version})}>В архив</button>
        </>}
      </li>)}</ul>
    </>}
  </section>;
}
