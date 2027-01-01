import Link from "next/link";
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
  const reviewMode=process.env.ABA_PUBLIC_REVIEW_MODE==="true";
  const plans = await publicPlans();
  return <PublicPage title={title} description={description}>
    {plans ? <SubscriptionPicker marketplace={plans} appearance="public" reviewMode={reviewMode}/> :
      <p role="status" className="public-card">Тарифы временно недоступны. Обновите страницу через несколько минут.</p>}
    <section className="public-card public-service-access" aria-labelledby="service-access-title">
      <h2 id="service-access-title">Как предоставляется услуга</h2>
      <p>AI Business Assistant — онлайн-сервис. Физических товаров и доставки нет: доступ предоставляется в личном кабинете организации.</p>
      <ol>
        <li>Выберите AI-агентов или пакет «Полный бизнес». Стоимость рассчитывается по текущим тарифам сервера.</li>
        <li>{reviewMode?"Регистрация и кабинет пока закрыты; публичная страница предназначена для проверки условий услуги.":"После открытия регистрации создайте аккаунт, подтвердите электронную почту и настройте организацию."}</li>
        <li>После подключения оплаты и подтверждения платежа активируется доступ к выбранным агентам на оплаченный период.</li>
      </ol>
      <p>Условия предоставления услуги, прекращения подписки и возврата средств описываются в договорных документах. Онлайн-оплата не принимается.</p>
      <ul>
        <li><Link prefetch={false} href="/legal/terms">Пользовательское соглашение</Link></li>
        <li><Link prefetch={false} href="/legal/offer">Оферта, условия оказания услуг и возврата средств</Link></li>
        <li><Link prefetch={false} href="/legal/requisites">Контакты и реквизиты продавца</Link></li>
      </ul>
    </section>
  </PublicPage>;
}
