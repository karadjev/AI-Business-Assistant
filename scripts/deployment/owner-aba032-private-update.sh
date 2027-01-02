#!/bin/bash
# Prepare in a verified root-only directory. Owner GO is required to run apply.
set -Eeuo pipefail
umask 077
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
[[ $EUID == 0 && $# == 2 && $1 =~ ^(plan|apply|rollback)$ && $2 =~ ^sha256:[a-f0-9]{64}$ ]]
action=$1
candidate=$2
base=/srv/aba-commercial
old=sha256:7cb9411b4f516e8cd68b578d4d74f1164b59f769e71966989cad3c2e08614fc0
profile=$base/profile.env
overlay=$base/qwen-local.worker.override.yml
state=$base/aba032-p0-change
docker_local=(/usr/bin/env -i PATH="$PATH" /usr/bin/docker --host unix:///var/run/docker.sock)
[[ "$candidate" != "$old" ]]
[[ -d "$base" && ! -L "$base" && $(stat -c '%u:%a' "$base") == 0:700 ]]
for file in "$profile" "$overlay"; do
  [[ -f "$file" && ! -L "$file" && $(stat -c %u "$file") == 0 ]]
done
printf '%s  %s\n' d8a6bf928e74e70b5b0943d6468abb56f5250fde72670e9428cca990d556a04f "$overlay" | sha256sum --status -c -
gid=$(getent group aba-llm | cut -d: -f3)
[[ "$gid" =~ ^[1-9][0-9]*$ && -S /run/aba-local-llm/model.sock ]]
compose() {
  local image=$1
  shift
  /usr/bin/env -i PATH="$PATH" ABA_LOCAL_LLM_GID="$gid" ABA_COMMERCIAL_API_IMAGE="$image" \
    /usr/bin/docker --host unix:///var/run/docker.sock compose -p aba-commercial \
    --env-file "$profile" -f "$base/release/infrastructure/deployment/compose.production.yml" -f "$overlay" "$@"
}
for image in "$old" "$candidate"; do
  [[ $("${docker_local[@]}" image inspect --format '{{.Id}} {{.Os}}/{{.Architecture}}' "$image") == "$image linux/amd64" ]]
done
id_for() {
  local service=$1 container
  container=$(compose "$old" ps -q "$service") || return 1
  [[ "$container" =~ ^[a-f0-9]{12,64}$ ]] || return 1
  container=$("${docker_local[@]}" inspect --type container --format '{{.Id}}' "$container") || return 1
  [[ "$container" =~ ^[a-f0-9]{64}$ ]] || return 1
  [[ $("${docker_local[@]}" inspect --format '{{index .Config.Labels "com.docker.compose.project"}} {{index .Config.Labels "com.docker.compose.service"}}' "$container") == "aba-commercial $service" ]] || return 1
  printf '%s\n' "$container"
}
postgres=$(id_for postgres)
proxy=$(id_for proxy)
web=$(id_for web)
[[ $("${docker_local[@]}" inspect --format '{{range .Mounts}}{{if eq .Destination "/var/lib/postgresql"}}{{.Name}}{{end}}{{end}}' "$postgres") == aba-commercial_database ]]
schema() {
  "${docker_local[@]}" exec -u postgres "$postgres" psql -XAt -v ON_ERROR_STOP=1 -d aba_commercial \
    -c 'SELECT version FROM platform.service_metadata WHERE singleton'
}
check_profile() {
  compose "$candidate" config --format json | /usr/bin/python3 -I -c '
import json,sys
c=json.load(sys.stdin); s=c["services"]
assert c["name"]=="aba-commercial" and set(s)=={"postgres","api","worker","web","migrate","proxy"}
assert c["networks"]["private"]["internal"] and all(not v.get("ports") for v in s.values())
for k in ("api","worker"):
    e=s[k]["environment"]
    assert e["ABA_REGISTRATION_ENABLED"]=="false" and e["ABA_YOOKASSA_ENABLED"]=="false"
    assert e["ABA_DISABLE_EMAIL_ACTIONS"]=="true"
    assert e["LLM_ENABLE_LIVE"]=="false" and e["LLM_PLATFORM_BUDGET_MICRORUB"]=="0"
    assert e["LLM_EXTERNAL_REQUESTS_AUTHORIZED"]=="false" and e["LLM_KILL_SWITCH"]=="true"
    assert not any(e.get(k) for k in ("ABA_QWEN_TEST_CHAT_ORGANIZATION","YOOKASSA_SECRET_KEY","YOOKASSA_SECRET_KEY_FILE","LLM_API_KEY","LLM_API_KEY_FILE"))
    assert e["TELEGRAM_TRANSPORT"]=="disabled" and e["WHATSAPP_TRANSPORT"]=="disabled"
    assert e["LLM_PROVIDER"]==("qwen_local" if k=="worker" else "disabled")
'
}
check_profile
check_runtime() {
  local expected=$1 service container
  [[ $(id_for postgres) == "$postgres" && $(id_for web) == "$web" && $(id_for proxy) == "$proxy" ]] || return 1
  for service in postgres web proxy api worker; do
    container=$(id_for "$service") || return 1
    [[ $("${docker_local[@]}" inspect --format '{{.State.Health.Status}}' "$container") == healthy ]] || return 1
    case "$service" in
      api|worker) [[ $("${docker_local[@]}" inspect --format '{{.Image}}' "$container") == "$expected" ]] || return 1 ;;
    esac
  done
}
if [[ "$action" == plan ]]; then
  [[ $(schema) == 57 ]]
  check_runtime "$old"
  echo 'PASS preflight plan: schema57, five healthy services, verified local images and closed profile'
  exit 0
fi
# GO files must be provisioned by root after the exact candidate has passed
# disposable rehearsal and the owner has verified off-host SEALED restore.
go_file=$base/OWNER-GO-ABA032-P0
[[ -f "$go_file" && ! -L "$go_file" && $(stat -c '%u:%a' "$go_file") == 0:600 ]]
[[ $(cat "$go_file") == "ABA032 $action $candidate PRIVATE_ONLY SEALED_RESTORE_PASS DISPOSABLE_PASS" ]]
exec 9>/run/lock/aba032-qwen-private-enable.lock
flock -n 9
write_profile_image() {
  local image=$1
  /usr/bin/python3 -I - "$profile" "$image" <<'PY'
import os,re,sys,tempfile
path,image=sys.argv[1:]
with open(path) as src:
    data,count=re.subn(r"^ABA_COMMERCIAL_API_IMAGE=sha256:[a-f0-9]{64}$","ABA_COMMERCIAL_API_IMAGE="+image,src.read(),flags=re.M)
if count!=1:
    raise SystemExit("invalid image selection in profile")
with tempfile.NamedTemporaryFile(mode="w",dir=os.path.dirname(path),delete=False) as out:
    out.write(data)
    out.flush()
    os.fsync(out.fileno())
    os.fchmod(out.fileno(),0o400)
os.replace(out.name,path)
PY
}
refresh_private() {
  "${docker_local[@]}" exec "$proxy" nginx -t || return 1
  "${docker_local[@]}" exec "$proxy" nginx -s reload || return 1
  curl -fsS --noproxy '*' --max-time 12 --cacert "$base/secrets/proxy_certificate" \
    --resolve app.ai-business-store.com:8443:172.30.248.10 \
    https://app.ai-business-store.com:8443/api/v1/auth/registration-options |
    /usr/bin/python3 -I -c 'import json,sys; v=json.load(sys.stdin); assert not v["email_code_enabled"] and not v["legal"]["version"]'
}
rollback() {
  local version
  compose "$candidate" stop api worker || return 1
  version=$(schema) || return 1
  case "$version" in
    58) compose "$candidate" run --rm --no-deps --pull never migrate migrate down || return 1 ;;
    57) ;;
    *) echo "BLOCKED rollback: unexpected schema $version" >&2; return 1 ;;
  esac
  [[ $(schema) == 57 ]] || return 1
  write_profile_image "$old" || return 1
  compose "$old" up -d --no-deps --pull never --wait --wait-timeout 120 api worker || return 1
  refresh_private || return 1
  check_runtime "$old" || return 1
  echo 'PASS rollback: schema57, original API/worker images, PRIVATE HTTPS'
}
if [[ "$action" == rollback ]]; then
  [[ -f "$state/image-id" && ! -L "$state/image-id" && $(cat "$state/image-id") == "$candidate" ]]
  rollback
  exit
fi
[[ $(schema) == 57 ]]
check_runtime "$old"
mkdir -m 0700 -- "$state"
printf '%s\n' "$candidate" > "$state/image-id"
install -m 0400 -- "$profile" "$state/profile.before"
# Backup before stopping anything. This hooks the existing encrypted backup only.
env -i PATH="$PATH" DOCKER_HOST=unix:///var/run/docker.sock /usr/bin/python3 -IB "$base/launch.py" backup > "$state/sealed.log"
grep -Eq '^SEALED [^ ]+ [a-f0-9]{64}$' "$state/sealed.log"
on_failure() {
  trap - ERR INT TERM
  if ! rollback; then
    echo 'CRITICAL: rollback failed; inspect private profile and database schema before retrying' >&2
  fi
  exit 1
}
trap on_failure ERR INT TERM
compose "$old" stop api worker
compose "$candidate" run --rm --no-deps --pull never migrate migrate up
[[ $(schema) == 58 ]]
compose "$candidate" up -d --no-deps --pull never --wait --wait-timeout 120 api worker
check_runtime "$candidate"
refresh_private
write_profile_image "$candidate"
trap - ERR INT TERM
echo 'PASS private update: schema58, closed registration, candidate API/worker and unchanged DB/web/proxy containers'
