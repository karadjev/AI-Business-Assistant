"use client";

import Link from "next/link";
import {useEffect, useRef, useState} from "react";
import {businessProfiles} from "@/lib/business-profiles";
import type {Organization} from "@/lib/session";
import {csrf} from "./IdentityForm";

export type OnboardingDraft = {description:string;profile:string;status:""|"draft"|"skipped"|"confirmed";revision:number};

const signals = [
  ["vehicle_service",/автосервис|ремонт авто|сто\b/i],
  ["auto_parts",/запчаст|автозапчаст/i],
  ["real_estate",/недвижим|риелтор|квартир/i],
  ["apparel",/одежд|обув|ателье/i],
  ["furniture",/мебел|мебель/i],
  ["building_materials",/стройматериал|строймагазин|пиломатериал/i],
  ["electronics",/электрон|гаджет|компьютер|телефон/i],
  ["personal_services",/услуг|салон|парикмах|мастер/i],
] as const;

export function SmartOnboarding({initial,org}: {initial:OnboardingDraft;org?:Organization}) {
  const [draft,setDraft] = useState(initial);
  const [description,setDescription] = useState(initial.description);
  const [profile,setProfile] = useState(initial.profile);
  const [open,setOpen] = useState(initial.status === "draft");
  const [preview,setPreview] = useState(false);
  const [error,setError] = useState("");
  const [saving,setSaving] = useState(false);
  const inFlight = useRef(false);
  const update = useRef<(status:OnboardingDraft["status"], text:string, selected:string)=>Promise<void>>(null);

  useEffect(() => {
    update.current = async (status,text,selected) => {
      if (inFlight.current) return;
      inFlight.current = true;
      setSaving(true);
      setError("");
      try {
        const response = await fetch("/api/v1/auth/onboarding", {
          method:"PUT", headers:{"Content-Type":"application/json","X-CSRF-Token":csrf()},
          body:JSON.stringify({description:text, profile:selected, status, revision:draft.revision}),
          signal:AbortSignal.timeout(8000),
        });
        if (!response.ok) {
          const result = await response.json().catch(() => null);
          throw new Error(result?.error?.message ?? "Не удалось сохранить настройку.");
        }
        setDraft(await response.json());
        if (status === "skipped" || status === "confirmed") setOpen(false);
      } catch (failure) {
        setError(failure instanceof Error && failure.name === "Error" ? failure.message : "Не удалось сохранить настройку. Повторите попытку.");
      } finally {
        inFlight.current = false;
        setSaving(false);
      }
    };
  },[draft.revision]);

  useEffect(() => {
    if (!open || saving || error || description.trim() === draft.description) return;
    const timer = window.setTimeout(() => void update.current?.("draft",description,""), 550);
    return () => window.clearTimeout(timer);
  },[description,draft.description,error,open,saving]);

  const selected = businessProfiles.find(item => item.id === profile);
  const suffix = org ? `?org=${org.id}` : "";
  const services = selected && ["personal_services","vehicle_service","vehicle_service_hybrid","real_estate"].includes(selected.id);
  const agents = services ? "Поддержка клиентов, продажи и аналитика" : "Поддержка клиентов, продажи и управление товарами";
  const confirmed = draft.status === "confirmed" ? businessProfiles.find(item => item.id === draft.profile) : undefined;

  return <section className="module-card onboarding-card" aria-labelledby="smart-onboarding-title">
    <h2 id="smart-onboarding-title">Настройка бизнеса</h2>
    {!open ? <>
      {confirmed && <p role="status">Профиль сохранён · {confirmed.label}</p>}
      {!confirmed && draft.status === "skipped" && <p role="status">Настройка отложена.</p>}
      {!confirmed && !draft.status && <p>Опишите бизнес, чтобы получить рекомендации по настройке кабинета.</p>}
      <button type="button" onClick={() => setOpen(true)}>{draft.status ? "Продолжить настройку" : "Настроить бизнес"}</button>
      {!draft.status && <button type="button" disabled={saving} onClick={() => void update.current?.("skipped",description,"")}>Настроить позже</button>}
      {!open && error && <p role="alert">{error}</p>}
      {confirmed && <nav aria-label="Следующие шаги">
        {!org ? <Link href="/dashboard/organizations/new">Создать организацию</Link> : <>
          {org.is_test && <><Link href={`/dashboard/onboarding${suffix}&flow=business`}>Применить профиль организации</Link>{" "}</>}
          <Link href={`/dashboard/onboarding${suffix}`}>Настройка и импорт каталога</Link>{" "}
          <Link href={`/dashboard/settings${suffix}#knowledge-heading`}>База знаний</Link>{" "}
          <Link href={`/dashboard/integrations${suffix}`}>Настройки каналов</Link>
        </>}
      </nav>}
    </> : <div className="identity-form">
      <label>Чем занимается ваш бизнес
        <textarea maxLength={1000} value={description} onChange={event => setDescription(event.target.value)}/>
      </label>
      <button type="button" disabled={!description.trim()} onClick={() => {
        const suggested = /автосервис|ремонт авто/i.test(description) && /запчаст/i.test(description)
          ? "vehicle_service_hybrid" : signals.find(([,pattern]) => pattern.test(description))?.[0];
        setProfile(suggested ?? "");
        setPreview(true);
      }}>Подобрать настройки</button>
      <label>Сфера деятельности
        <select value={profile} onChange={event => {setProfile(event.target.value); setPreview(true);}}>
          <option value="">Выберите сферу вручную</option>
          {businessProfiles.map(item => <option key={item.id} value={item.id}>{item.label}</option>)}
        </select>
      </label>
      {preview && (selected ? <div>
        <p>Рекомендуемые агенты · {agents}.</p>
        <p>{services ? "Дальше заполните услуги и график приёма." : "Дальше заполните профиль и подключите импорт каталога."} Добавьте базу знаний и настройте Telegram или WhatsApp, если используете эти каналы.</p>
      </div> : <p>По описанию пока нельзя выбрать сферу. Укажите её вручную.</p>)}
      <button type="button" className="primary" disabled={!selected || saving} onClick={() => void update.current?.("confirmed",description,profile)}>Подтвердить профиль</button>
      <button type="button" disabled={saving} onClick={() => void update.current?.("skipped",description,"")}>Настроить позже</button>
      {saving && <p role="status">Сохраняем прогресс…</p>}
      {error && <p role="alert">{error} <button type="button" disabled={saving} onClick={() => void update.current?.("draft",description,"")}>Повторить сохранение</button></p>}
    </div>}
  </section>;
}
