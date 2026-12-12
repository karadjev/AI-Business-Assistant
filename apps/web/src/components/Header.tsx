"use client";

import Link from "next/link";
import {usePathname} from "next/navigation";
import {BrandMark} from "./BrandMark";
import {Icon} from "./ProductUI";
import {ThemeSwitch} from "./ThemeSwitch";

const pages = [["/", "Главная"], ["/#capabilities", "Возможности"], ["/#workflow", "Решения"],
  ["/dashboard/team#subscription", "Тарифы"], ["/status", "Ресурсы"]];

export function Header() {
  const path = usePathname();
  if (path.startsWith("/dashboard")) return null;
  return <header className={path === "/" ? "header approved-header" : "header public-header"}>
    <Link prefetch={false} href="/" className="brand"><BrandMark/><span>AI Business Assistant</span></Link>
    <nav aria-label="Основная навигация">
      {pages.map(([href,label]) => <Link key={href} prefetch={false} href={href} aria-current={href === path ? "page" : undefined}>{label}</Link>)}
    </nav>
    <div className="public-header-actions">
      <ThemeSwitch/>
      <Link prefetch={false} className="button secondary" href="/login">Войти</Link>
      <Link prefetch={false} className="button primary" href="/register">Зарегистрироваться <Icon name="arrow"/></Link>
    </div>
  </header>;
}
