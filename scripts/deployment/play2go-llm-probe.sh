#!/bin/bash
# Invoked as an unprivileged user by the isolated operator probe unit.
set -euo pipefail
umask 077
bundle=/opt/aba-release-qa
export PATH="$bundle/bin:/usr/bin:/bin"
export PLAYWRIGHT_BROWSERS_PATH="$bundle/browsers" NEXT_TELEMETRY_DISABLED=1
unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy

test "$(id -u)" -ne 0
test "${LLM_LOCAL_SOCKET:-}" = /run/aba-local-llm/model.sock
test -r "${CREDENTIALS_DIRECTORY:?}/inference-key"
work=$(mktemp -d)
pids=()
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  for pid in "${pids[@]}"; do wait "$pid" 2>/dev/null || true; done
  if [[ -f "$work/data/postmaster.pid" ]]; then pg_ctl -D "$work/data" -m fast -w stop >/dev/null; fi
  rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 143' TERM
mkdir "$work/socket" "$work/web"
initdb -D "$work/data" --username=postgres --auth=trust --encoding=UTF8 --no-locale >/dev/null
pg_ctl -D "$work/data" -l "$work/db.log" -o "-h '' -k $work/socket -p 55450" -w start >/dev/null
export PGHOST="$work/socket" PGPORT=55450 POSTGRES_USER=postgres POSTGRES_DB=aba_test
export APP_DB_PASSWORD=synthetic_probe_app MIGRATOR_DB_PASSWORD=synthetic_probe_migrator
createdb -U postgres aba_test
sh "$bundle/init.sh" >/dev/null
export MIGRATION_DATABASE_URL="postgresql://aba_migrator@localhost:55450/aba_test?host=$PGHOST&sslmode=disable"
export DATABASE_URL="postgresql://aba_app@localhost:55450/aba_test?host=$PGHOST&sslmode=disable"
export ABA_BROWSER_ADMIN_DATABASE_URL="postgresql://postgres@localhost:55450/aba_test?host=$PGHOST&sslmode=disable"
export ABA_BROWSER_FIXTURE_BIN="$bundle/bin/browserfixture"
export APP_ENV=test HTTP_ADDR=127.0.0.1:31810 PUBLIC_ORIGIN=http://127.0.0.1:31544
export AUTH_EMAIL_KEY=$(printf '4d%.0s' {1..32})
export LLM_PROVIDER=openai_compatible LLM_MODEL=qwen3-1.7b-q8-0 ABA_LOCAL_LLM_TEST=true
export LLM_LOCAL_BASE_URL=http://127.0.0.1:18081/v1 LLM_LOCAL_KEY_FILE="$CREDENTIALS_DIRECTORY/inference-key"
export LLM_INPUT_TOKENS=6000 LLM_OUTPUT_TOKENS=88 LLM_TIMEOUT=20s REQUEST_TIMEOUT=25s
export LLM_ENABLE_LIVE=false LLM_EXTERNAL_REQUESTS_AUTHORIZED=false LLM_KILL_SWITCH=true LLM_PLATFORM_BUDGET_MICRORUB=0
export INGUSH_LEXICON_PATH="$bundle/paydadosh.tsv"
export TELEGRAM_ENABLED=true TELEGRAM_TRANSPORT=mock TELEGRAM_SENDING_ENABLED=false
export TELEGRAM_EXTERNAL_REQUESTS_AUTHORIZED=false TELEGRAM_SENDING_KILL_SWITCH=true
export TELEGRAM_ENCRYPTION_KEY=$(printf '6d%.0s' {1..32})
export WHATSAPP_ENCRYPTION_KEY=$(printf '7e%.0s' {1..32})
export WHATSAPP_LIVE_ENABLED=false WHATSAPP_EXTERNAL_REQUESTS_AUTHORIZED=false WHATSAPP_MONETARY_BUDGET_RUB=0 WHATSAPP_SENDING_KILL_SWITCH=true
export INSTAGRAM_ENABLED=false
export SMTP_ADDR=127.0.0.1:1025
export API_BASE_URL=http://127.0.0.1:31810 PORT=31544 HOSTNAME=127.0.0.1 SMOKE_WEB_URL="$PUBLIC_ORIGIN"
export ABA_LANGUAGE_RELIABILITY_E2E=1
export ABA_WEB_ROOT="$bundle/web" ABA_WEB_SOURCE="$bundle/web-source"
node "$bundle/artifacts.cjs" verify
"$bundle/bin/migrate" up >"$work/migrate.log" 2>&1
"$bundle/bin/api" >"$work/api.log" 2>&1 &
pids+=("$!")
"$bundle/bin/worker" >"$work/worker.log" 2>&1 &
pids+=("$!")
(cd "$bundle/web/.next/standalone" && exec node server.js) >"$work/next.log" 2>&1 &
pids+=("$!")
for attempt in {1..60}; do
  for pid in "${pids[@]}"; do kill -0 "$pid"; done
  if curl -fsS "$API_BASE_URL/health/ready" -o /dev/null 2>/dev/null &&
     curl -fsS "$PUBLIC_ORIGIN/login" -o /dev/null 2>/dev/null; then break; fi
  sleep .5
done
node "$bundle/artifacts.cjs" served
(cd "$bundle/web" && node node_modules/@playwright/test/cli.js test language-reliability.spec.ts --output="$work/web")
printf 'PASS API LLM\nPASS WORKER LLM\nPASS TENANT ISOLATION\n'
