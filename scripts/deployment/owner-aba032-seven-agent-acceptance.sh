#!/bin/bash
# Runs only against a fresh database in its own internal Docker network.
set -Eeuo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
[[ $EUID == 0 && ( $# == 2 || $# == 3 ) && $2 =~ ^[a-f0-9]{64}$ ]]
candidate=${3:-}
[[ -z "$candidate" || "$candidate" =~ ^sha256:[a-f0-9]{64}$ ]]
BASE=/srv/aba-commercial
DOCKER=(/usr/bin/env -i PATH="$PATH" /usr/bin/docker --host unix:///var/run/docker.sock)
ROOT=$(mktemp -d /var/tmp/aba032-accept.XXXXXXXX)
prefix="aba032-accept-${ROOT##*.}"
db="$prefix-db"
worker="$prefix-worker"
net="$prefix-net"
vol="$prefix-data"
cleanup() {
  local result=$?
  trap - EXIT
  if (( result != 0 )); then
    "${DOCKER[@]}" logs --tail 35 "$worker" 2>/dev/null || true
  fi
  "${DOCKER[@]}" rm -f "$worker" "$db" >/dev/null 2>&1 || true
  "${DOCKER[@]}" volume rm "$vol" >/dev/null 2>&1 || true
  "${DOCKER[@]}" network rm "$net" >/dev/null 2>&1 || true
  rm -rf -- "$ROOT"
  exit "$result"
}
trap cleanup EXIT
mkdir "$ROOT/db" "$ROOT/secrets" "$ROOT/worker-secrets"
install -m 0555 -- "$1" "$ROOT/acceptance"
printf '%s  %s\n' "$2" "$ROOT/acceptance" | sha256sum --strict -c -
worker_image=$("${DOCKER[@]}" inspect --type container --format '{{.Image}}' aba-commercial-worker-1)
db_image=$("${DOCKER[@]}" inspect --type container --format '{{.Image}}' aba-commercial-postgres-1)
for service in worker postgres; do
  [[ $("${DOCKER[@]}" inspect --format '{{index .Config.Labels "com.docker.compose.project"}} {{index .Config.Labels "com.docker.compose.service"}}' "aba-commercial-$service-1") == "aba-commercial $service" ]]
done
gid=$(getent group aba-llm | cut -d: -f3)
[[ "$gid" =~ ^[1-9][0-9]*$ && -S /run/aba-local-llm/model.sock ]]
[[ $(stat -c '%u:%a' "$BASE/secrets/llm_commercial_key") == 10001:400 ]]
if [[ $("${DOCKER[@]}" inspect --format '{{.State.Health.Status}}' aba-commercial-worker-1) != healthy ]]; then
  echo 'BLOCKED: installed worker is not healthy' >&2
  exit 1
fi
if [[ -n "$candidate" ]]; then
  [[ "$worker_image" != "$candidate" ]]
  [[ $("${DOCKER[@]}" image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' "$candidate") == "$candidate linux/amd64" ]]
  worker_image=$candidate
fi
printf 'WORKER_IMAGE=%s\n' "$worker_image"
# The runtime requires the DNS name postgres and database name aba_commercial.
# Both names are confined to this new network and empty, uniquely named volume.
"${DOCKER[@]}" network create --internal --ipv6=false "$net" >/dev/null
"${DOCKER[@]}" volume create "$vol" >/dev/null
password=$(openssl rand -hex 24)
app=$(openssl rand -hex 24)
migrator=$(openssl rand -hex 24)
cat > "$ROOT/db.env" <<EOF
POSTGRES_DB=aba_commercial
POSTGRES_USER=postgres
POSTGRES_PASSWORD=$password
APP_DB_PASSWORD=$app
MIGRATOR_DB_PASSWORD=$migrator
EOF
# Generate a one-use certificate and synthetic DB roles in this directory.
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=postgres \
  -addext subjectAltName=DNS:postgres -keyout "$ROOT/db/server.key" -out "$ROOT/db/server.crt" >/dev/null 2>&1
chown 70:70 "$ROOT/db/server.key"
chmod 0400 "$ROOT/db/server.key"
chmod 0755 "$ROOT/db"
chmod 0644 "$ROOT/db/server.crt"
cp "$ROOT/db/server.crt" "$ROOT/secrets/db_ca"
cat > "$ROOT/db/init.sh" <<'INIT'
set -eu
psql --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" -v ON_ERROR_STOP=1 \
  -v app="$APP_DB_PASSWORD" -v migrator="$MIGRATOR_DB_PASSWORD" <<'SQL'
CREATE ROLE aba_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD :'migrator';
CREATE ROLE aba_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD :'app';
REVOKE ALL ON DATABASE aba_commercial FROM PUBLIC;
GRANT CONNECT ON DATABASE aba_commercial TO aba_migrator,aba_app;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA platform AUTHORIZATION aba_migrator;
GRANT USAGE ON SCHEMA platform TO aba_app;
ALTER ROLE aba_migrator IN DATABASE aba_commercial SET search_path=platform,pg_catalog;
ALTER ROLE aba_app IN DATABASE aba_commercial SET search_path=platform,pg_catalog;
CREATE TABLE platform.test_safety(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),marker text NOT NULL);
INSERT INTO platform.test_safety(marker) VALUES ('aba-synthetic-isolated');
GRANT SELECT ON platform.test_safety TO aba_migrator,aba_app;
SQL
INIT
chmod 0644 "$ROOT/db/init.sh"
"${DOCKER[@]}" run -d --pull never --name "$db" --network "$net" --network-alias postgres \
  --env-file "$ROOT/db.env" -v "$vol:/var/lib/postgresql" -v "$ROOT/db:/accept-db:ro" \
  -v "$ROOT/db/init.sh:/docker-entrypoint-initdb.d/10-isolated.sh:ro" "$db_image" \
  postgres -c ssl=on -c ssl_cert_file=/accept-db/server.crt -c ssl_key_file=/accept-db/server.key >/dev/null
for ((i=0;i<60;i++)); do
  if "${DOCKER[@]}" exec "$db" pg_isready -h 127.0.0.1 -d aba_commercial >/dev/null 2>&1; then break; fi
  sleep 1
done
(( i < 60 )) || { echo 'BLOCKED: disposable PostgreSQL did not start' >&2; exit 1; }
suffix='?sslmode=verify-full&sslrootcert=/run/secrets/db_ca'
printf '%s' "postgresql://aba_app:$app@postgres/aba_commercial$suffix" > "$ROOT/secrets/database_url"
printf '%s' "postgresql://aba_migrator:$migrator@postgres/aba_commercial$suffix" > "$ROOT/secrets/migration_url"
printf '%s' "$(openssl rand -hex 32)" > "$ROOT/secrets/retention_key"
openssl rand -hex 32 > "$ROOT/secrets/auth_email_key"
for key in db_ca database_url retention_key auth_email_key; do
  install -o 10001 -g 10001 -m 0400 "$ROOT/secrets/$key" "$ROOT/worker-secrets/$key"
done
install -o 10001 -g 10001 -m 0400 "$BASE/secrets/llm_commercial_key" "$ROOT/worker-secrets/llm_commercial_key"
chown 10001:10001 "$ROOT/worker-secrets"
chown -R 10001:10001 "$ROOT/secrets"
# The worker polls only this disposable database. The test waits for task
# completion without mounting the Docker socket.
cat > "$ROOT/runtime.env" <<'EOF'
APP_ENV=production
ABA_RUNTIME_PROFILE=production
PUBLIC_ORIGIN=https://acceptance.example.test
ABA_REGISTRATION_ENABLED=false
ABA_YOOKASSA_ENABLED=false
ABA_DISABLE_EMAIL_ACTIONS=true
DATABASE_URL_FILE=/run/secrets/database_url
AUTH_EMAIL_KEY_FILE=/run/secrets/auth_email_key
CATALOG_RETENTION_KEY_FILE=/run/secrets/retention_key
LLM_PROVIDER=qwen_local
LLM_MODEL=qwen3-1.7b-q8-0
ABA_LLM_APPROVED=true
LLM_ENABLE_LIVE=false
LLM_EXTERNAL_REQUESTS_AUTHORIZED=false
LLM_KILL_SWITCH=true
LLM_PLATFORM_BUDGET_MICRORUB=0
TELEGRAM_TRANSPORT=disabled
TELEGRAM_EXTERNAL_REQUESTS_AUTHORIZED=false
TELEGRAM_SENDING_ENABLED=false
TELEGRAM_SENDING_KILL_SWITCH=true
WHATSAPP_TRANSPORT=disabled
WHATSAPP_LIVE_ENABLED=false
WHATSAPP_EXTERNAL_REQUESTS_AUTHORIZED=false
WHATSAPP_SENDING_KILL_SWITCH=true
WHATSAPP_MONETARY_BUDGET_RUB=0
EOF
run_scope=(--pull never --network "$net" --read-only --cap-drop ALL --security-opt no-new-privileges
  --user 10001:10001 --memory 448m --cpus .4)
"${DOCKER[@]}" run -d "${run_scope[@]}" --name "$worker" --group-add "$gid" -v "$ROOT/worker-secrets:/run/secrets:ro" \
  --env-file "$ROOT/runtime.env" -v /run/aba-local-llm:/run/aba-commercial-llm:ro "$worker_image" worker >/dev/null
test_scope=()
if [[ -n "$candidate" ]]; then
  install -o 10001 -g 10001 -m 0400 "$ROOT/worker-secrets/llm_commercial_key" "$ROOT/secrets/llm_commercial_key"
  test_scope=(--group-add "$gid" --env-file "$ROOT/runtime.env" -e ABA032_CANDIDATE=1
    -v /run/aba-local-llm:/run/aba-commercial-llm:ro)
fi
"${DOCKER[@]}" run --rm "${run_scope[@]}" "${test_scope[@]}" -e ABA_TEST_COMMERCIAL32=1 -e ABA032_EXTERNAL_WORKER=1 \
  -v "$ROOT/secrets:/run/secrets:ro" -v "$ROOT/acceptance:/aba-test:ro" --entrypoint /aba-test "$worker_image" \
  -test.v -test.timeout=240s -test.run '^TestABA032Commercial$'
"${DOCKER[@]}" exec "$worker" /app/runtime-entrypoint worker-live
