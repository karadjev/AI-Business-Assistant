"use client";

import Link from "next/link";
import {usePathname} from "next/navigation";
import {useRef} from "react";
import {publicNavigation} from "@/lib/public-site";
import {Icon} from "./ProductUI";
import {BrandMark} from "./BrandMark";
import {ThemeSwitch} from "./ThemeSwitch";

export function Header({reviewMode=false}: {reviewMode?:boolean}) {
  const path = usePathname();
  const menu = useRef<HTMLDetailsElement>(null);
  if (path.startsWith("/dashboard")) return null;

  const links = publicNavigation.filter(([href])=>!reviewMode||href==="/"||href==="/pricing").map(([href,label]) =>
    <Link key={href} prefetch={false} href={href} aria-current={href === path ? "page" : undefined}
      onClick={()=>{if (menu.current) menu.current.open = false;}}>{label}</Link>);
  return <header className={path === "/" ? "header approved-header" : "header public-header"}>
    <Link prefetch={false} href="/" className="brand"><BrandMark/><span>AI Business Assistant</span></Link>
    <nav className="public-nav-desktop" aria-label="Основная навигация">{links}</nav>
    <details className="public-nav-mobile" ref={menu} onKeyDown={event=>{
      if (event.key === "Escape" && menu.current?.open) {
        menu.current.open = false;
        menu.current.querySelector("summary")?.focus();
      }
    }}>
      <summary aria-label="Меню"><Icon name="menu"/></summary>
      <nav aria-label="Основная навигация">{links}
        {!reviewMode&&<Link prefetch={false} href="/register" onClick={()=>{if(menu.current)menu.current.open=false;}}>Создать кабинет</Link>}
      </nav>
    </details>
    <div className="public-header-actions">
      <ThemeSwitch/>
      {reviewMode?<span role="status">Регистрация и оплата закрыты</span>:<><Link prefetch={false} className="button secondary" href="/login">Войти</Link>
      <Link prefetch={false} className="button primary" href="/register">Зарегистрироваться</Link></>}
    </div>
  </header>;
}
