#!/bin/bash
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
root=$PWD
tools="$root/.local/aba002-tools"
checkpoint="$root/.local/aba007/demo-checkpoint"
web="$root/.local/aba006/build/apps/web"
export PATH="$tools/go/bin:$root/.local/aba005/postgres/bin:$tools/node-v24.15.0-darwin-x64/bin:/usr/bin:/bin"
export GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOCACHE="$tools/go-cache" GOMODCACHE="${GOMODCACHE:-${HOME:-/Users/$(id -un)}/go/pkg/mod}"
export GOTELEMETRY=off NEXT_TELEMETRY_DISABLED=1 PLAYWRIGHT_BROWSERS_PATH="$tools/playwright"
unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy

mode=${1:-serve}
api_port=31808
web_port=31542
case "$mode" in
  local-llm)
    web="${ABA_LOCAL_WEB_ROOT:-$root/.local/aba009/build/apps/web}"
    api_port=31810
    web_port=31544
    export INGUSH_LEXICON_PATH="$tools/ingush-frequency/data/ingush_frequency_2026_11.tsv"
    ;;
  mvp-checkpoint|mvp-serve)
    checkpoint="$root/.local/aba007/mvp-checkpoint"
    web="$root/.local/aba007/mvp-build/apps/web"
    api_port=31809
    web_port=31543
    export INGUSH_LEXICON_PATH="$tools/ingush-frequency/data/ingush_frequency_2026_11.tsv"
    ;;
esac
case "$mode" in
  checkpoint|serve|mvp-checkpoint|mvp-serve|local-llm) ;;
  *) echo 'Usage: scripts/aba-demo.sh checkpoint|serve|mvp-checkpoint|mvp-serve|local-llm' >&2; exit 2 ;;
esac
run=$(mktemp -d "$root/.local/aba007/demo.XXXXXX")
pids=()
cleanup() {
  for pid in ${pids[@]+"${pids[@]}"}; do kill "$pid" 2>/dev/null || true; done
  for pid in ${pids[@]+"${pids[@]}"}; do wait "$pid" 2>/dev/null || true; done
  if [[ -f "$run/data/postmaster.pid" ]]; then pg_ctl -D "$run/data" -m fast -w stop; fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
bin="$checkpoint/bin"
if [[ "$mode" == *checkpoint || "$mode" == local-llm ]]; then
  bin="$run/bin"
  mkdir "$bin"
  ABA_WEB_ROOT="$web" ABA_WEB_SOURCE="$root/apps/web" node scripts/build-env/artifacts.cjs verify
  go -C apps/api build -o "$bin/" ./cmd/api ./cmd/worker ./cmd/migrate ./tests/browserfixture
else
  (cd "$checkpoint" && shasum -a 256 -c binaries.sha256)
fi

socket=$(mktemp -d /tmp/aba007-socket.XXXXXX)
initdb -D "$run/data" --username=postgres --auth=trust --encoding=UTF8 --no-locale > "$run/initdb.log"
pg_ctl -D "$run/data" -l "$run/postgres.log" -o "-h '' -k $socket -p 55442" -w start
export PGHOST="$socket" PGPORT=55442 POSTGRES_USER=postgres POSTGRES_DB=aba_test
export APP_DB_PASSWORD=synthetic_demo_runtime MIGRATOR_DB_PASSWORD=synthetic_demo_migrator
createdb -U postgres aba_test
sh infrastructure/postgres/init.sh > "$run/roles.log"
export MIGRATION_DATABASE_URL="postgresql://aba_migrator@postgres:55442/aba_test?host=$socket&sslmode=disable"
export DATABASE_URL="postgresql://aba_app@postgres:55442/aba_test?host=$socket&sslmode=disable"
export ABA_BROWSER_ADMIN_DATABASE_URL="postgresql://postgres@postgres:55442/aba_test?host=$socket&sslmode=disable"
export ABA_BROWSER_FIXTURE_BIN="$bin/browserfixture"
export APP_ENV=test HTTP_ADDR="127.0.0.1:$api_port" PUBLIC_ORIGIN="http://127.0.0.1:$web_port"
export SMTP_ADDR=127.0.0.1:1025
export AUTH_EMAIL_KEY=$(printf '4d%.0s' {1..32})
export LLM_PROVIDER=mock LLM_PLATFORM_BUDGET_MICRORUB=0 LLM_ENABLE_LIVE=false LLM_EXTERNAL_REQUESTS_AUTHORIZED=false LLM_KILL_SWITCH=true
export TELEGRAM_ENABLED=true TELEGRAM_TRANSPORT=mock TELEGRAM_SENDING_ENABLED=false TELEGRAM_EXTERNAL_REQUESTS_AUTHORIZED=false TELEGRAM_SENDING_KILL_SWITCH=true
export TELEGRAM_ENCRYPTION_KEY=$(printf '6d%.0s' {1..32})
export WHATSAPP_ENCRYPTION_KEY=$(printf '7e%.0s' {1..32})
export WHATSAPP_LIVE_ENABLED=false WHATSAPP_EXTERNAL_REQUESTS_AUTHORIZED=false WHATSAPP_MONETARY_BUDGET_RUB=0 WHATSAPP_SENDING_KILL_SWITCH=true
export INSTAGRAM_ENABLED=false
if [[ "$mode" == local-llm ]]; then
  printf '%s\n' "$$" > "$root/.local/aba009/avero.pid"
  export LLM_PROVIDER=openai_compatible LLM_MODEL="${ABA_LOCAL_LLM_MODEL:-qwen3-4b-q4-k-m}"
  export LLM_LOCAL_BASE_URL="${ABA_LOCAL_LLM_BASE_URL:-http://127.0.0.1:8080/v1}"
  export LLM_LOCAL_SOCKET="${ABA_LOCAL_LLM_SOCKET:-}" LLM_LOCAL_KEY_FILE="${ABA_LOCAL_LLM_KEY_FILE:-}"
  export LLM_INPUT_TOKENS=6000 LLM_OUTPUT_TOKENS=88 LLM_TIMEOUT=20s REQUEST_TIMEOUT=25s ABA_LOCAL_LLM_TEST=true
fi
"$bin/migrate" up > "$run/migrate.log" 2>&1
"$bin/api" > "$run/api.log" 2>&1 &
pids+=("$!")
"$bin/worker" > "$run/worker.log" 2>&1 &
pids+=("$!")
export API_BASE_URL="http://127.0.0.1:$api_port" PORT="$web_port" HOSTNAME=127.0.0.1 SMOKE_WEB_URL="$PUBLIC_ORIGIN"
(cd "$web/.next/standalone" && exec node server.js) > "$run/web.log" 2>&1 &
pids+=("$!")
for attempt in {1..70}; do
  for pid in ${pids[@]+"${pids[@]}"}; do kill -0 "$pid"; done
  if curl -fsS "$API_BASE_URL/health/ready" -o /dev/null 2>/dev/null &&
     curl -fsS "$PUBLIC_ORIGIN/login" -o /dev/null 2>/dev/null; then break; fi
  sleep 0.2
done
curl -fsS "$API_BASE_URL/health/ready" -o /dev/null
ABA_WEB_ROOT="$web" ABA_WEB_SOURCE="$web" node scripts/build-env/artifacts.cjs served
"$bin/browserfixture" demo "$(uuidgen | tr '[:upper:]' '[:lower:]')" > "$run/dzort-group.json"
"$bin/browserfixture" demo "$(uuidgen | tr '[:upper:]' '[:lower:]')" dzort-ruslan > "$run/dzort-ruslan.json"
"$bin/browserfixture" demo "$(uuidgen | tr '[:upper:]' '[:lower:]')" installment > "$run/installment.json"
if [[ "$mode" == *checkpoint ]]; then
  specs=(demo-production.spec.ts)
  if [[ "$mode" == mvp-checkpoint ]]; then specs+=(installment-demo.spec.ts); fi
  (cd "$web" && node node_modules/@playwright/test/cli.js test "${specs[@]}" --global-timeout=300000 --output="$run/browser") | tee "$run/browser.log"
  mkdir "$checkpoint"
  cp -R "$bin" "$checkpoint/bin"
  (cd "$checkpoint" && shasum -a 256 bin/{api,worker,migrate,browserfixture} > binaries.sha256)
  git rev-parse HEAD > "$checkpoint/base-commit"
  git diff --binary > "$checkpoint/working-tree.patch"
  cp apps/api/migrations/00043_agent_admission.sql "$checkpoint/"
  if [[ "$mode" == mvp-checkpoint ]]; then
    cp apps/api/migrations/000{44,45}_*.sql "$checkpoint/"
  fi
  printf '%s\n' "$run" > "$checkpoint/verification-run"
else
  printf 'Login: %s/login\nSynthetic credentials and organization IDs: %s/{dzort-group,dzort-ruslan,installment}.json\n' "$PUBLIC_ORIGIN" "$run"
  wait
fi
