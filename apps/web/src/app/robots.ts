import type {MetadataRoute} from "next";
import {siteOrigin} from "@/lib/public-site";

export default function robots():MetadataRoute.Robots {
  return {rules:{userAgent:"*",allow:"/",disallow:["/api/","/dashboard","/reset-password","/verify-email"]},
    sitemap:`${siteOrigin}/sitemap.xml`};
}
