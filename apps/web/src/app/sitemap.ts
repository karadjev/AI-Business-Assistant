import type {MetadataRoute} from "next";
import {publicNavigation, siteOrigin} from "@/lib/public-site";

export default function sitemap():MetadataRoute.Sitemap {
  return [...publicNavigation.map(([path])=>({url:new URL(path,siteOrigin).href})), {url:`${siteOrigin}/status`}];
}
