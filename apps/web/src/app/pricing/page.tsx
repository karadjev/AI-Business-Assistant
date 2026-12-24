import {connection} from "next/server";
import {PublicPage} from "@/components/PublicPage";
import {SubscriptionPicker} from "@/components/SubscriptionPicker";
import {apiBaseURL} from "@/lib/config";
import {publicMetadata} from "@/lib/public-site";
import type {Marketplace} from "@/lib/subscriptions";

const title = "Тарифы";
const description = "Выберите отдельных AI-агентов или полный пакет AI Business Assistant.";
export const metadata = publicMetadata("/pricing", title, description);

export default async function Pricing() {
  await connection();
  let plans:Marketplace|null = null;
  try {
    const response = await fetch(`${apiBaseURL()}/api/v1/subscription-plans`,{cache:"no-store",redirect:"error",signal:AbortSignal.timeout(4000)});
    if (response.ok) plans = await response.json();
  } catch { /* Render the catalog unavailable state. */ }
  return <PublicPage title={title} description={description}>
    {plans ? <SubscriptionPicker marketplace={plans} appearance="public"/> :
      <p role="status" className="public-card">Тарифы временно недоступны. Обновите страницу через несколько минут.</p>}
  </PublicPage>;
}
