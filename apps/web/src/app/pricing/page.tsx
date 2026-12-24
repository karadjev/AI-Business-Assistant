import {connection} from "next/server";
import {PublicPage} from "@/components/PublicPage";
import {SubscriptionPicker} from "@/components/SubscriptionPicker";
import {publicPlans} from "@/lib/public-plans";
import {publicMetadata} from "@/lib/public-site";

const title = "Тарифы";
const description = "Выберите отдельных AI-агентов или полный пакет AI Business Assistant.";
export const metadata = publicMetadata("/pricing", title, description);

export default async function Pricing() {
  await connection();
  const plans = await publicPlans();
  return <PublicPage title={title} description={description}>
    {plans ? <SubscriptionPicker marketplace={plans} appearance="public"/> :
      <p role="status" className="public-card">Тарифы временно недоступны. Обновите страницу через несколько минут.</p>}
  </PublicPage>;
}
