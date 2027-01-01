import Link from "next/link";
import {connection} from "next/server";
import {publicSeller} from "@/lib/public-seller";
import {publicMetadata} from "@/lib/public-site";

export const metadata = publicMetadata("/legal/requisites", "Реквизиты", "Сведения о продавце и документы AI Business Assistant.");

export default async function Requisites() {
  await connection();
  const seller = publicSeller();
  return <main className="public-card legal-document" id="main" tabIndex={-1}>
    <h1>Реквизиты</h1>
    {seller ? <dl>
      <dt>Продавец</dt><dd>{seller.fullName}</dd>
      <dt>Статус</dt><dd>{seller.status}</dd>
      <dt>ИНН</dt><dd>{seller.inn}</dd>
      <dt>Электронная почта</dt><dd>{seller.email}</dd>
      {seller.phone && <><dt>Контактный телефон</dt><dd><a href={`tel:${seller.phone}`}>{seller.phone}</a></dd></>}
      {seller.publicAddress && <><dt>Почтовый адрес</dt><dd>{seller.publicAddress}</dd></>}
    </dl> : <p>Реквизиты продавца пока не опубликованы.</p>}
    <p>Онлайн-оплата временно недоступна.</p>
    <nav aria-label="Тарифы и условия">
      <Link href="/pricing">Тарифы</Link>
      <Link href="/legal/terms">Пользовательское соглашение</Link>
      <Link href="/legal/offer">Оферта, условия оказания услуг и возврата средств</Link>
    </nav>
  </main>;
}
