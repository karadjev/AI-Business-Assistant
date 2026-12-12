"use client";

import {useEffect, useSyncExternalStore} from "react";

const modes = ["system","light","dark"] as const;
const names = {system:"как в системе",light:"светлая",dark:"тёмная"};
type Theme = typeof modes[number];
let sessionMode:Theme = "system";

function read():Theme {
  try {
    const mode = localStorage.getItem("aba-theme");
    return mode === "dark" || mode === "light" ? mode : "system";
  } catch {
    return sessionMode;
  }
}
function subscribe(fn:()=>void) {
  window.addEventListener("storage",fn);
  window.addEventListener("aba-theme",fn);
  return ()=>{
    window.removeEventListener("storage",fn);
    window.removeEventListener("aba-theme",fn);
  };
}
function apply(mode:Theme) {
  if (mode === "system") delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = mode;
}

export function ThemeSwitch() {
  const mode = useSyncExternalStore<Theme>(subscribe,read,()=>"system");
  const next = modes[(modes.indexOf(mode)+1)%modes.length];
  useEffect(()=>apply(read()),[mode]);
  return <button type="button" className="theme-switch" title={`Следующая тема — ${names[next]}`}
    aria-label={`Тема: ${names[mode]}. Переключить`} onClick={()=>{
      sessionMode = next;
      try {localStorage.setItem("aba-theme",next);} catch {/* Private browsing may disable storage. */}
      apply(next);
      window.dispatchEvent(new Event("aba-theme"));
    }}>
    <svg aria-hidden="true" viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor"
      strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round">
      {mode === "light" ? <path d="M12 2v2m0 16v2M2 12h2m16 0h2M4.9 4.9l1.4 1.4m11.4 11.4 1.4 1.4m0-14.2-1.4 1.4M6.3 17.7l-1.4 1.4M17 12a5 5 0 1 1-10 0 5 5 0 0 1 10 0Z"/>
        : mode === "dark" ? <path d="M20 15.3A8.8 8.8 0 0 1 8.7 4 8.6 8.6 0 1 0 20 15.3Z"/>
        : <path d="M3 5h18v13H3zM8 21h8m-4-3v3"/>}
    </svg>
    <span className="theme-label">Оформление</span>
  </button>;
}
