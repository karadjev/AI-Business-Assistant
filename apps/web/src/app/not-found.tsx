import Link from "next/link";

export default function NotFound() {
  return <main className="status-page" id="main" tabIndex={-1}>
    <p className="eyebrow">Ошибка 404</p>
    <h1>Страница не найдена</h1>
    <p className="lead">Проверьте адрес или вернитесь на главную.</p>
    <Link prefetch={false} href="/" className="button primary">На главную</Link>
  </main>;
}
