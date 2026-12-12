import type {Metadata} from "next";

export const siteOrigin = "https://ai-business-store.com";
export const siteName = "AI Business Assistant";
export const publicNavigation = [
  ["/", "Главная"], ["/features", "Возможности"], ["/solutions", "Решения"],
  ["/pricing", "Тарифы"], ["/resources", "Ресурсы"],
] as const;

export function publicMetadata(path:string, title:string, description:string):Metadata {
  return {
    title: path === "/" ? {absolute:siteName} : title,
    description,
    alternates:{canonical:path},
    openGraph:{title: path === "/" ? siteName : `${title} · ${siteName}`, description, url:path,
      siteName, locale:"ru_RU", type:"website", images:[{url:"/approved-home-art.webp",width:740,height:512,alt:siteName}]},
  };
}
