# AI Business Assistant — допуск коммерческого релиза

- [ ] Проверенный Linux amd64 пакет со схемой из манифеста и закреплёнными образами. На Play2Go подтверждены активный манифест, фактическая схема и том.
- [ ] Свежий backup с проверенными SHA-256 и оглавлением. На отдельном томе пройдены восстановление, миграции, API, worker, очереди, FORCE RLS и проверка двух tenant-контекстов. Повторное восстановление исходного снимка подтверждает путь отката данных. Перед cutover утверждён порядок сверки записей после снимка.
- [ ] Синтетический тест Play2Go прошёл через изолированные API и worker, общий Unix-сокет с авторизацией и Qwen3 1.7B. Подтверждены лимиты, отсутствие OOM и swap, а также доступность рабочих контейнеров. Отдельно согласован и проверен допуск к рабочим организациям, поскольку текущий адаптер требует `aba_test`.
- [ ] Носитель заполнил и подтвердил корпус. По варианту с PaydaDosh достигнуто минимум 90% по каждой группе однозначных обращений. Все неоднозначные случаи получили безопасное уточнение или передачу. Приёмка учитывает ошибки и фактические ответы.
- [ ] Для каждого включаемого канала подтверждены связь с правильным tenant, webhook, получение и доставка на разрешённый тестовый аккаунт, лимиты и kill switch. Worker выбирает официальный Cloud transport через `WHATSAPP_TRANSPORT=live` в контуре разработки. Для выбора обязательны ключ шифрования и `WHATSAPP_GRAPH_VERSIONS`. В этом режиме исходящие вызовы заблокированы существующим kill switch. Рабочий запуск требует отдельного допуска live provisioning, финансовой политики и DB-очереди.
- [ ] Владелец дал GO на конкретный манифест и состав пилота. Условия подписок и доступ к данным проверены для подключаемых организаций.

## Каналы

**WhatsApp Cloud API.** Нужны Meta App ID и App Secret, WABA ID, ID зарегистрированного телефонного номера, токен пользователя системы с доступом к нужным активам и разрешениями `whatsapp_business_messaging` и `whatsapp_business_management` для управления, поддерживаемая приложением версия Graph API, отдельный verify token и HTTPS webhook с подпиской на `messages`. Для исходящих сообщений согласуйте бюджет, окно диалога и утверждённые шаблоны, если они потребуются. [Meta WhatsApp Business Platform](https://developers.facebook.com/documentation/business-messaging/whatsapp/overview/) · [Подпись webhook Meta](https://developers.facebook.com/docs/graph-api/webhooks/getting-started/) · [Разрешения и номер WhatsApp](https://developers.facebook.com/docs/graph-api/reference/whats-app-business-account/phone_numbers/)

**Telegram.** Нужны токен выделенного бота из BotFather, согласованный публичный HTTPS-домен webhook, отдельный секрет webhook, идентификаторы разрешённых тестовых пользователей и привязка бота к организации. Включение внешних запросов и отправки согласуется отдельно. [Telegram Bot API](https://core.telegram.org/bots/api#setwebhook)

## Корпус для носителя

Откройте `.local/aba-language-acceptance/acceptance-for-review.csv` как CSV UTF-8. В `group` указан язык или группа неоднозначных случаев. Заполните `text`, `history`, `intent`, `entities`, `meaning`, `expected_action` и `acceptable_reply`. В пустой истории используйте `[]`, без сущностей — `{}`. В `expected_faq` укажите утверждённый вопрос FAQ, если он применим. Сохраните идентификаторы. Поставьте `native_verified` и псевдоним в `reviewer` только после проверки. Для русских контролей подходит `reviewed_russian`.

```sh
python3 scripts/aba-language-acceptance.py .local/aba-language-acceptance/acceptance-for-review.csv
```

На ручной проверке результатов отметьте `answer_ok=1` для неоднозначной реплики только после проверки, что уточнение или передача безопасны и ответ не утверждает неподтверждённые условия. Команда `python3 scripts/aba-language-acceptance.py --score /path/to/scorecard.csv` выводит итоговый `language_gate`. Порог 90% и безопасность пяти неоднозначных случаев обязательны одновременно.

## Прогон через root VNC

Комплект ABA-010 размещается в закрытом каталоге `/home/aba-admin/aba-release-010`. В нём находятся статические Linux amd64 бинарники Go, скрипты, PaydaDosh и контрольные суммы. Подготовка на сервере использует уже кешированные PostgreSQL и вспомогательные образы активного релиза. Для синтетической проверки API и worker достаточно Python 3 и Docker, браузер и Node.js не требуются. Модель и llama.cpp берутся из действующего офлайн-комплекта.

Владелец сверяет SHA-256 архива с отчётом и распаковывает его в новый root-owned каталог `/opt/aba-release-qa`. В `/root/aba-active.json` с режимом 0600 внесите значения из действующей серверной записи.

```json
{
  "release": "/srv/aba/path-to-active-release",
  "manifest_sha256": "<active-manifest-sha256>",
  "env": "/srv/aba/path-to-active-env",
  "project": "aba-private-staging",
  "override": "/srv/aba/path-to-active-volume.yml",
  "volume": "<actual-active-volume>"
}
```

Команда в root VNC:

```sh
python3 /opt/aba-release-qa/scripts/deployment/play2go-prepare-rehearsal.py
```

Подготовка сверит манифест и активную запись, соберёт только локальный образ API из проверенных бинарников и создаст отдельный Compose env с новыми секретами. Кандидат для прогона использует активный web-образ как неизменяемую зависимость. Проверка нового frontend в этот комплект не входит. Для проверок модели временная PostgreSQL использует сокет внутри закрытого каталога и синтетическую `aba_test`. На ошибке скрипт сохраняет приватный снимок и журнал в `/var/backups/aba-release-rehearsal-*`. Полный root-прогон и проверка режима деплоя рабочего контура остаются условиями выпуска.
