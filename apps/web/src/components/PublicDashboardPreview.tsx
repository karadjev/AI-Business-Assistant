import {Icon} from "./ProductUI";
import {PreviewMetrics} from "./PreviewMetrics";

export function PublicDashboardPreview() {
  return <figure className="aba-sample">
    <div className="aba-sample-head">
      <strong>Обзор бизнеса</strong>
      <span>За неделю</span>
    </div>
    <PreviewMetrics/>
    <details className="aba-approval">
      <summary><span className="aba-approval-icon"><Icon name="orders"/></span>
        <span><strong>Заказ №1042</strong><small>Ждёт подтверждения</small></span><b>14 990 ₽</b><Icon name="chevron"/></summary>
      <div><strong>Беспроводные наушники · 1 шт.</strong><p>Агент проверил наличие и подготовил заявку. Сотрудник подтверждает резерв в кабинете.</p></div>
    </details>
    <figcaption>Демо · синтетические данные</figcaption>
  </figure>;
}
