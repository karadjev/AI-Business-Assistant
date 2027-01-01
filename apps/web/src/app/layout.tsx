import Link from "next/link";
import {connection} from "next/server";
import {siteOrigin} from "@/lib/public-site";
import type {Metadata,Viewport} from "next";
import {SkipLink} from "@/components/SkipLink";
import {Header} from "@/components/Header";
import "./site.css";
export const viewport:Viewport={viewportFit:"cover"};
export async function generateMetadata():Promise<Metadata>{await connection();return {metadataBase:new URL(process.env.ABA_PUBLIC_ORIGIN??siteOrigin),title:{default:"AI Business Assistant",template:"%s · AI Business Assistant"},description:"Семь AI-агентов для торговли и услуг. Обращения, каталог, финансы и согласования в одном кабинете."};}
export default async function RootLayout({children}:{children:React.ReactNode}){await connection();const reviewMode=process.env.ABA_PUBLIC_REVIEW_MODE==="true";return <html lang="ru" suppressHydrationWarning><head><link rel="preload" href="/brand/inter-400.woff2" as="font" type="font/woff2" crossOrigin="anonymous"/><link rel="preload" href="/brand/manrope-700-core.woff2" as="font" type="font/woff2" crossOrigin="anonymous"/><script dangerouslySetInnerHTML={{__html:'try{var t=localStorage.getItem("aba-theme");if(t==="light"||t==="dark")document.documentElement.dataset.theme=t}catch{}'}}/></head><body><SkipLink/><Header reviewMode={reviewMode}/>{children}<footer className="public-footer"><span>AI Business Assistant</span><nav aria-label="Справочная навигация">{!reviewMode&&<Link prefetch={false} href="/resources">Руководство</Link>}<Link prefetch={false} href="/legal/requisites">Реквизиты</Link>{!reviewMode&&<Link prefetch={false} href="/status">Состояние системы</Link>}</nav></footer></body></html>}
