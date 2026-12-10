# AI Business Assistant — допуск коммерческого релиза

- [ ] Проверенный Linux amd64 пакет со схемой из манифеста и закреплёнными образами. На Play2Go подтверждены активный манифест, фактическая схема и том.
- [ ] Свежий backup с проверенными SHA-256 и оглавлением. На отдельном томе пройдены восстановление, миграции, API, worker, очереди, FORCE RLS и проверка двух tenant-контекстов. Повторное восстановление исходного снимка подтверждает путь отката данных. Перед cutover утверждён порядок сверки записей после снимка.
- [ ] Синтетический тест Play2Go прошёл через изолированные API и worker, общий Unix-сокет с авторизацией и Qwen3 1.7B. Подтверждены лимиты, отсутствие OOM и swap, а также доступность рабочих контейнеров. Отдельно согласован и проверен допуск к рабочим организациям, поскольку текущий адаптер требует `aba_test`.
- [ ] Носитель заполнил и подтвердил корпус. По варианту с PaydaDosh достигнуто минимум 90% по каждой группе однозначных обращений. Все неоднозначные случаи получили безопасное уточнение или передачу. Приёмка учитывает ошибки и фактические ответы.
- [ ] Для каждого включаемого канала подтверждены связь с правильным tenant, webhook, получение и доставка на разрешённый тестовый аккаунт, лимиты и kill switch. В рабочем коде WhatsApp пока использует `Mock{}`. Официальная отправка через worker требует отдельной проверки перед включением канала.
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

Используйте копию `scripts/deployment` из проверенного пакета в `/opt/aba-rehearsal`. Владелец заполняет защищённый файл `/root/aba-rehearsal.json` с режимом 0600. Значения active берутся из действующей серверной записи. SHA-256 обоих манифестов берутся из проверенных записей выпуска. Для кандидата подготовьте отдельный Compose env с локальными закреплёнными образами, отдельным комплектом staging-секретов и свободной внутренней подсетью.

```json
{
  "active": {
    "release": "/srv/aba/path-to-active-release",
    "manifest_sha256": "<active-manifest-sha256>",
    "env": "/srv/aba/path-to-active-env",
    "project": "aba-private-staging",
    "override": "/srv/aba/path-to-active-volume.yml",
    "volume": "<actual-active-volume>"
  },
  "candidate_release": "/srv/aba/path-to-verified-candidate",
  "candidate_manifest_sha256": "<candidate-manifest-sha256>",
  "candidate_env": "/srv/aba/path-to-isolated-candidate-env",
  "unit": "/opt/aba-rehearsal/aba-local-llm.service",
  "synthetic_smoke": "/opt/aba-rehearsal/play2go-llm-probe.sh",
  "synthetic_user": "aba-llm"
}
```

Используйте пример `infrastructure/deployment/aba-local-llm.service.example` под именем из конфига и подготовьте пользователя, группу и проверенный `/etc/aba-local-llm/runtime.path` по ABA-008. Синтетический probe использует готовые Linux-артефакты из `/opt/aba-release-qa`. В `bin` нужны API, worker, migrate, browserfixture, PostgreSQL и Node. Нужны также `init.sh` из `infrastructure/postgres`, проверенный `paydadosh.tsv`, `artifacts.cjs`, каталог исходников `web-source`, каталог уже собранного `web` с тестом `language-reliability.spec.ts` и локальный Chromium в `browsers`. Служба использует существующие модель и бинарник. Проверенный комплект для Linux готовится отдельно от рабочего Compose.

Команда в root VNC:

```sh
python3 /opt/aba-rehearsal/play2go-release-rehearsal.py
```

Снимок и приватные результаты остаются в `/var/backups/aba-release-rehearsal-*`. Скрипт очищает только созданные им временные проекты и службу. Рабочая БД используется для снимка и проверок чтения. Тест модели использует отдельную синтетическую `aba_test`. На ошибке сохраните каталог результатов. При отсутствии ресурсов или проверенного комплекта запуск прервётся.
