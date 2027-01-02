# ABA-032. Private PASS и подготовка страниц модерации

## Факт эксплуатации на 02.01.2027, 13:35 МСК

Подтверждено владельцем. Новый SEALED расшифрован и восстановлен вне VPS на Mac с OpenSSL 3. Независимый SHA исходного потока совпал, schema 57, FORCE RLS 92, billing FORCE RLS 5, очистка изолированного контейнера и тома PASS. Активный публичный сертификат резервирования сменён по Owner GO, прежний сертификат, код и архивы сохранены. Штатный сервис создал новый GCM-архив, его offhost-восстановление тоже прошло.

Применение `c66b7ff` на VPS завершилось с EXIT 0. Кандидат API/worker — `sha256:b4cd6fa1cb9facaece4f79db3aa34f5527f2829235a6cc00966464e01d55a723`. Схема 58, 5/5 healthy, PRIVATE HTTPS, регистрация закрыта, DB/web/proxy сохранили контейнеры, backup timer active. Старый публичный сайт ответил HTTP 200. Релиз и восстановление повторно не запускаются. Скрипты preflight для исходной схемы 57 уже не являются проверкой состояния 58.

Локальная сверка Docker подтвердила оба image ID, linux/amd64, UID/GID 10001 и web entrypoint `/guard/web-entrypoint.cjs`. VPS-сверка действующего контейнера оставлена read-only шагом перед публикацией.

НПД без ИП подтверждён ФНС на 02.01.2027 по сообщению владельца. Защищённый черновик остаётся у владельца. Юридическое согласование и разрешение на публичный доступ ещё отсутствуют.

## Только страницы модерации

1. **До любого публичного изменения.** Владелец и юрист утверждают точные редакции, тексты и перечень публичных полей продавца. Зафиксировать версии, SHA согласованных материалов и точный web image ID. Нужен отдельный Owner GO только для `app.ai-business-store.com`, перечисленных страниц и срока публикации. Подтвердить по данным Play2Go фактическую площадку БД/тома, бэкапов, поддержки и сетевых журналов. DE-3 — предположение. До письменной проверки по 152-ФЗ ч. 5 ст. 18 реальных клиентов не допускать. Проверить обработку IP в edge, хостинге и иных промежуточных сервисах даже при отсутствии форм.
2. **Read-only проверка образа на VPS.** Сравнить фактический web image ID в Root VNC с сохранённым `sha256:d4c56e4dd4ab323b96d3f2a515acc4112d0e40fd20876c6a4223eb994b83394a`. Образ API/worker при этом должен быть `b4cd6fa1…`. Проверить лейблы project/service и health. Не выводить `docker inspect` целиком. Одновременный запуск другого vhost с тем же hostname запрещён: определить активный include, сохранить SHA и обратимую копию именно этого файла/ссылки. Старый `ai-business-store.com` и его vhost не входят в операцию.
3. **Сначала закрытый web.** Установить согласованный публичный JSON как отдельный web-only secret с правами 0400 и UID приложения. Черновик не переносить. Текущий код рендерит оферту и соглашение из внутреннего API, поэтому в закрытом контуре подтвердить 200 нужной редакции обоих документов и корректный экран реквизитов. Отсутствие действующей редакции в режиме модерации даёт 404 и блокирует активацию edge. Активация правовых версий требует отдельного утверждения и выполняется под владельцем по штатной процедуре; ручная SQL-подмена запрещена. Использовать существующий web-only override. Не пересоздавать API, worker, БД и proxy; после пересоздания только web выполнить `nginx -t` и reload **закрытого** прокси для нового upstream IP, как в ABA-032. Снять ID неизменяемых контейнеров до и после.
4. **Edge только после GO.** Подготовить на базе `infrastructure/deployment/yookassa-moderation-edge.nginx.conf.example` отдельный host-scoped include с публичным сертификатом/SAN и проверкой частного upstream CA. В текущем примере allowlist уже есть, но его нельзя включать как есть: он не закрывает методы и передаёт IP/заголовки через общий include. До допуска добавить server-level `if ($request_method !~ ^(GET|HEAD)$) { return 405; }` и `if ($is_args != "") { return 404; }`. Для review vhost использовать отдельный include с `proxy_pass_request_headers off;`, `proxy_pass_request_body off;`, пустыми `Content-Length`, `Cookie`, `Authorization`, `X-Forwarded-For`, `X-Real-IP` и `Forwarded`; передавать только фиксированные Host и proto, сохранять проверку TLS upstream. Скрыть `Set-Cookie`, отключить журналы запросов и аналитику, не подключать внешние ресурсы, формы, CDN-логи или трекеры. Удалить из публичного allowlist все маршруты кроме `/`, `/pricing`, `/legal/offer`, `/legal/terms`, `/legal/requisites` и проверенных неизменяемых файлов страницы. Закрыть всё остальное через `return 404`. Сверить итоговую конфигурацию без вывода секретов, `nginx -t`, затем reload только после утверждения. Отсутствие подтверждённого DNS или сертификата для нового host — стоп, не повод менять старый сайт.
5. **Smoke и откат.** Из внешней сети без auth проверить GET/HEAD 200 пяти страниц и нужных assets, валидный TLS, отсутствие `Set-Cookie`, форм, сторонних запросов и личных ссылок. Сравнить утверждённые версии и публичные поля приватно, в отчёт вернуть только результат. POST/PUT/PATCH и запросы с query не должны попадать в приложение. Проверить 404 для `/login`, `/register`, `/dashboard`, `/api/v1/auth/register`, `/api/v1/webhooks/yookassa`, `/_next/image` и произвольного пути. При любом расхождении первым отключить только новый include, вернуть точную сохранённую конфигурацию нового host, `nginx -t` и reload. Затем снять review override с web и перезагрузить закрытый прокси, если web пересоздан. Проверить закрытый маршрут нового хоста, HTTP 200 старого и исходный состав сервисов. Передача URL в модерацию допускается только после smoke PASS.

Smoke после публикации, запуск из внешней сети. Тела и реквизиты не выводятся. Повторить вручную только контентную сверку в браузере.

```bash
(
  set -euo pipefail
  origin=https://app.ai-business-store.com
  probe=(curl --noproxy '*' -sS -o /dev/null --max-time 12 -w '%{http_code}')
  for route in / /pricing /legal/offer /legal/terms /legal/requisites; do
    test "$("${probe[@]}" "$origin$route")" = 200
    test "$("${probe[@]}" -I "$origin$route")" = 200
    curl --noproxy '*' -fsSI --max-time 12 "$origin$route" |
      awk 'tolower($0) ~ /^set-cookie:/ { found=1 } END { exit found }'
  done
  for route in /login /register /dashboard /api/v1/auth/register /api/v1/webhooks/yookassa /_next/image /not-in-allowlist; do
    test "$("${probe[@]}" "$origin$route")" = 404
  done
  test "$("${probe[@]}" -X POST "$origin/pricing")" = 405
  test "$("${probe[@]}" "$origin/pricing?probe=synthetic")" = 404
  test "$("${probe[@]}" https://ai-business-store.com/)" = 200
  echo 'PASS public read-only status checks'
)
```

Ориентиры: [текущая редакция ч. 5 ст. 18](https://www.consultant.ru/document/cons_doc_LAW_61801/cbf4e15b7c330f9372e876cdf2bc928bad7950ef/), [разъяснение Минцифры](https://www.consultant.ru/document/cons_doc_LAW_511584/), [проверка сайта ЮKassa](https://yookassa.ru/docs/support/payments/onboarding/arrangement), [ответ ЮKassa о приёме платежей самозанятыми](https://yookassa.ru/questions/q279/). Для НПД без ИП не обещать оплату от ИП/организаций, пока для данного магазина нет документального подтверждения провайдера и утверждённого сценария расчётов. НПД сам по себе такого подтверждения не даёт.

### Проверка идентификаторов на VPS без изменения сервисов

```bash
/usr/bin/env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin \
  /usr/bin/docker --host unix:///var/run/docker.sock inspect \
  --format '{{.Name}} {{.Image}} {{index .Config.Labels "com.docker.compose.project"}} {{index .Config.Labels "com.docker.compose.service"}} {{.State.Health.Status}}' \
  aba-commercial-web-1 aba-commercial-api-1 aba-commercial-worker-1
```

## Команды для владельца после отдельных разрешений

Команды выполняются вне рабочего контура. Никаких внешних отправок и запросов к торговому API в ходе подготовки не было.

### Brevo — одна отправка на конкретный утверждённый адрес

Подтвердить в Brevo sender, выбрать один контролируемый тестовый inbox и отдельную SMTP-учётную запись с ключом SMTP. Секреты вводятся интерактивно без аргументов CLI, Git или чата. Этот тест проверяет доставку через Brevo с доверенной машины, а не VPS relay приложения. Принятие письма SMTP и доставка в inbox — разные наблюдения. При неоднозначном исходе проверить события Brevo, не повторять автоматически. [Документация SMTP](https://developers.brevo.com/docs/smtp-integration)

```bash
python3 - <<'PY'
from email.message import EmailMessage
from getpass import GetPassWarning, getpass
import re, smtplib, ssl, warnings

warnings.simplefilter("error", GetPassWarning)

approved = input("Одобрен ровно один тест Brevo? Введите BREVO SINGLE: ")
if approved != "BREVO SINGLE":
    raise SystemExit("Отправка не разрешена.")
sender = input("Подтверждённый sender: ").strip()
recipient = input("Единственный утверждённый тестовый recipient: ").strip()
for address in (sender, recipient):
    if not re.fullmatch(r"[A-Za-z0-9._+%-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}", address):
        raise SystemExit("Ожидается один email.")
login = getpass("SMTP login: ")
key = getpass("SMTP key: ")
message = EmailMessage()
message["From"] = sender
message["To"] = recipient
message["Subject"] = "ABA-032 SMTP — synthetic single test"
message.set_content("Синтетическое письмо проверки доставки. Ответ не требуется.")
try:
    with smtplib.SMTP("smtp-relay.brevo.com", 587, timeout=15) as session:
        session.ehlo()
        session.starttls(context=ssl.create_default_context())
        session.ehlo()
        session.login(login, key)
        refusals = session.send_message(message, from_addr=sender, to_addrs=[recipient])
        if refusals:
            raise SystemExit("SMTP не принял получателя. Проверьте события вручную.")
except (OSError, smtplib.SMTPException):
    raise SystemExit("Доставка не подтверждена. Проверьте события Brevo перед любым повтором.")
print("SMTP принял одно письмо. Проверьте доставку в утверждённый inbox.")
PY
```

### ЮKassa — только тестовый магазин, без callback

После разрешения владельца создать контрольную операцию в тестовом магазине через его кабинет или тестовую платёжную форму с тестовой картой и синтетическими данными. Для проверки отмены оставить её в `waiting_for_capture`. Затем выполнить проверку через API тестового магазина. Перед любым действием проверяется `test: true`, сумма, валюта и ID по ответу провайдера. Команда умеет только прочитать и отменить уже существующую тестовую операцию. Никаких `create` или `capture` по неизвестным учётным данным. Повтор отмены выполняется только тем же ключом идемпотентности. Успех sandbox не подтверждает выдачу доступа в приложении или приём callback. [Тестовые магазины](https://yookassa.ru/docs/support/merchant/payments/implement/test-store) · [Тестирование API](https://yookassa.ru/developers/payment-acceptance/testing-and-going-live/testing)

```bash
python3 - <<'PY'
from getpass import GetPassWarning, getpass
import base64, json, re, urllib.request, uuid, warnings

warnings.simplefilter("error", GetPassWarning)

if input("Это подтверждённый тестовый магазин? Введите YOOKASSA TEST: ") != "YOOKASSA TEST":
    raise SystemExit("Доступ не разрешён.")
shop = input("ShopID тестового магазина: ").strip()
key = getpass("Secret key тестового магазина: ")
payment = input("ID операции из тестового магазина: ").strip()
expected = input("Сумма по тестовой форме, например 100.00: ").strip()
if not re.fullmatch(r"[0-9]{1,24}", shop) or not re.fullmatch(r"[a-zA-Z0-9_-]{1,64}", payment) or not re.fullmatch(r"[0-9]{1,6}\.[0-9]{2}", expected):
    raise SystemExit("Некорректный ID или сумма.")
authorization = "Basic " + base64.b64encode(f"{shop}:{key}".encode()).decode()

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None

opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
base = "https://api.yookassa.ru/v3/payments/" + payment

def request(url, method="GET", headers=None, data=None):
    req = urllib.request.Request(url, method=method, data=data,
                                 headers={"Authorization": authorization, **(headers or {})})
    try:
        with opener.open(req, timeout=12) as res:
            obj = json.load(res)
    except (OSError, ValueError):
        raise SystemExit("Ответ не подтверждён. Сверьте операцию в тестовом кабинете.")
    if obj.get("id") != payment or obj.get("test") is not True or obj.get("amount") != {"value": expected, "currency": "RUB"}:
        raise SystemExit("Тестовый флаг, сумма или ID не совпали. Операция остановлена.")
    return obj

current = request(base)
print("Подтверждён test=true. Статус:", current.get("status", "unknown"))
if current.get("status") == "waiting_for_capture" and input("Для отмены ровно этой тестовой операции введите CANCEL TEST: ") == "CANCEL TEST":
    idem = str(uuid.uuid4())
    print("Ключ идемпотентности:", idem, flush=True)
    reply = request(base + "/cancel", "POST", {"Idempotence-Key": idem, "Content-Type": "application/json"}, b"{}")
    if reply.get("status") != "canceled":
        raise SystemExit("Отмена ещё не подтверждена. Сверьте статус через GET.")
    print("Тестовая отмена подтверждена.")
PY
```
