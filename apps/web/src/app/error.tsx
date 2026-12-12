"use client";
import Link from "next/link";
export default function ErrorPage({reset}:{reset:()=>void}){return <main id="main" tabIndex={-1} className="status-page"><h1>Не удалось загрузить страницу</h1><p>Повторите загрузку. Если страница по-прежнему недоступна, откройте главную.</p><div className="page-actions"><button className="primary" onClick={reset}>Повторить</button><Link prefetch={false} className="button secondary" href="/">На главную</Link></div></main>}
