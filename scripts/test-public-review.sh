#!/bin/sh
# Test only the newly built web image against a synthetic read-only price API.
# Neither an existing database nor any real integration is used.
set -eu
if [ "$#" -gt 1 ] || { [ "$#" -eq 1 ] && [ "$1" != '--http-only' ]; }; then
  echo 'Usage: test-public-review.sh [--http-only]' >&2; exit 2
fi
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
WEB="$ROOT/apps/web"
TMP=$(mktemp -d)
FIXTURE_PID=''
WEB_PID=''
cleanup() {
  if [ -n "$WEB_PID" ]; then kill "$WEB_PID" 2>/dev/null || true; wait "$WEB_PID" 2>/dev/null || true; fi
  if [ -n "$FIXTURE_PID" ]; then kill "$FIXTURE_PID" 2>/dev/null || true; wait "$FIXTURE_PID" 2>/dev/null || true; fi
  rm -rf "$TMP"
}
trap cleanup EXIT HUP INT TERM
cd "$WEB"
test -f .next/standalone/server.js
test -d .next/static
test -d public
# Replicate the standalone image's normal static-file layout for local acceptance.
mkdir -p .next/standalone/.next/static .next/standalone/public
cp -a .next/static/. .next/standalone/.next/static/
cp -a public/. .next/standalone/public/
node "$ROOT/scripts/public-review-fixture.mjs" >"$TMP/fixture.log" 2>&1 &
FIXTURE_PID=$!
wait_for() {
  url=$1; pid=$2; logfile=$3
  for _ in $(seq 1 60); do
    if ! kill -0 "$pid" 2>/dev/null; then cat "$logfile"; return 1; fi
    if curl --fail --silent --max-time 2 "$url" >/dev/null; then return 0; fi
    sleep 1
  done
  cat "$logfile"; return 1
}
wait_for http://127.0.0.1:18080/api/v1/subscription-plans "$FIXTURE_PID" "$TMP/fixture.log"
start_web() {
  ABA_PUBLIC_SELLER="$1" ABA_PUBLIC_REVIEW_MODE=true ABA_PUBLIC_ORIGIN=https://app.ai-business-store.com API_BASE_URL=http://127.0.0.1:18080 NODE_ENV=production NEXT_TELEMETRY_DISABLED=1 HOSTNAME=127.0.0.1 PORT=13000 node .next/standalone/server.js >"$TMP/web.log" 2>&1 &
  WEB_PID=$!
  wait_for http://127.0.0.1:13000/pricing "$WEB_PID" "$TMP/web.log"
}
start_web ''
python3 -B "$ROOT/scripts/check-public-review-http.py" closed
python3 -B "$ROOT/scripts/check-public-review-http.py" moderation
# Browser check uses the repository's existing Playwright configuration, including its sandbox settings.
status=0
if [ "$#" -eq 0 ]; then
  ABA_PUBLIC_REVIEW_MODE=true SMOKE_WEB_URL=http://127.0.0.1:13000 ABA_OPENUI_PRICING_FIXTURE=1 npm run test:smoke -- tests/requisites.spec.ts tests/open-ui-public.spec.ts tests/yookassa-moderation-readonly.spec.ts || status=$?
else
  echo 'HTTP_ONLY: Playwright NOT RUN (not a full acceptance pass)'
fi
# Verify separately through the actual server response, including approved, synthetic fields only.
kill "$WEB_PID"; wait "$WEB_PID" 2>/dev/null || true; WEB_PID=''
start_web '{"ownerApproved":true,"fullName":"Тестовый Продавец","inn":"990000000041","status":"self_employed","email":"seller@example.test","phone":"+10000000000","publicAddress":"Тестовый почтовый адрес, 1","secret":"SYNTHETIC_DO_NOT_RENDER"}'
python3 -B "$ROOT/scripts/check-public-review-http.py" approved
exit "$status"
