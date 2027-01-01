import type {Metadata} from "next";

export const siteOrigin = process.env.ABA_PUBLIC_ORIGIN ?? "https://ai-business-store.com";
export const siteName = "AI Business Assistant";
export const publicNavigation = [
  ["/", "Главная"], ["/features", "Возможности"], ["/solutions", "Решения"],
  ["/pricing", "Тарифы"], ["/resources", "Ресурсы"],
] as const;

export function publicMetadata(path:string, title:string, description:string):Metadata {
  const origin = process.env.ABA_PUBLIC_ORIGIN ?? "https://ai-business-store.com";
  const url = new URL(path, origin).toString();
  return {
    title: path === "/" ? {absolute:siteName} : title,
    description,
    alternates:{canonical:url},
    openGraph:{title: path === "/" ? siteName : `${title} · ${siteName}`, description, url,
      siteName, locale:"ru_RU", type:"website"},
  };
}
