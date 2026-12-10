#!/bin/bash
# Invoked as an unprivileged user by the isolated operator probe unit.
set -euo pipefail
umask 077
bundle=/opt/aba-release-qa
export PATH="$bundle/bin:/usr/bin:/bin"
unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy

test "$(id -u)" -ne 0
test "${LLM_LOCAL_SOCKET:-}" = /run/aba-local-llm/model.sock
test -r "${CREDENTIALS_DIRECTORY:?}/inference-key"
test -S "${ABA_SYNTHETIC_PG_SOCKET:?}/.s.PGSQL.5432"
work=$(mktemp -d)
pids=()
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  for pid in "${pids[@]}"; do wait "$pid" 2>/dev/null || true; done
  rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 143' TERM
export DATABASE_URL="postgresql://aba_app@postgres/aba_test?host=$ABA_SYNTHETIC_PG_SOCKET&sslmode=disable"
export ABA_BROWSER_ADMIN_DATABASE_URL="postgresql://postgres@postgres/aba_test?host=$ABA_SYNTHETIC_PG_SOCKET&sslmode=disable"
export ABA_BROWSER_FIXTURE_BIN="$bundle/bin/browserfixture"
export ABA_PROBE_LOG_DIR="$work"
export APP_ENV=test HTTP_ADDR=127.0.0.1:31810 PUBLIC_ORIGIN=http://127.0.0.1:31810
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
"$bundle/bin/api" >"$work/api.log" 2>&1 &
pids+=("$!")
"$bundle/bin/worker" >"$work/worker.log" 2>&1 &
pids+=("$!")
for attempt in {1..60}; do
  for pid in "${pids[@]}"; do kill -0 "$pid"; done
  if curl -fsS "$PUBLIC_ORIGIN/health/ready" -o /dev/null 2>/dev/null; then break; fi
  sleep .5
done
curl -fsS "$PUBLIC_ORIGIN/health/ready" -o /dev/null
python3 "$bundle/play2go-api-probe.py"
