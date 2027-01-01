#!/usr/bin/env bash
# Root VNC only. Opts the private aba-commercial worker into the host-local Qwen
# socket. No other service, network, schema, public route, or provider is changed.
set -Eeuo pipefail
umask 077

readonly BASE=/srv/aba-commercial
readonly RELEASE="$BASE/release"
readonly COMPOSE_FILE="$RELEASE/infrastructure/deployment/compose.production.yml"
readonly PROFILE="$BASE/profile.env"
readonly SOURCE_OVERRIDE=/home/aba-admin/aba032/qwen-local.worker.override.yml
readonly OVERRIDE="$BASE/qwen-local.worker.override.yml"
readonly SOURCE_KEY=/opt/avero-llm-qwen3-1.7b/api.key
readonly KEY="$BASE/secrets/llm_commercial_key"
readonly EXPECTED_OVERRIDE_SHA=d8a6bf928e74e70b5b0943d6468abb56f5250fde72670e9428cca990d556a04f
readonly QWEN_GID=987
readonly PROJECT=aba-commercial

if [[ ${EUID} -ne 0 ]]; then
  echo 'BLOCKED: run only in Root VNC as root.' >&2
  exit 1
fi
unset DOCKER_CONTEXT
export DOCKER_HOST=unix:///var/run/docker.sock
if [[ ! -S /var/run/docker.sock ]]; then
  echo 'BLOCKED: expected local Docker socket is unavailable.' >&2
  exit 1
fi
exec 9>/run/lock/aba032-qwen-private-enable.lock
flock -n 9 || { echo 'BLOCKED: another ABA-032 private operation is running.' >&2; exit 1; }

stage_verified_override() {
  install -o root -g root -m 0600 -- "$1" "$2" &&
    printf '%s  %s\n' "$EXPECTED_OVERRIDE_SHA" "$2" | sha256sum --check --status
}

echo 'STEP 1/7: verify private release and protected overlay copy'
[[ -f "$COMPOSE_FILE" && ! -L "$COMPOSE_FILE" && -f "$PROFILE" && ! -L "$PROFILE" &&
   -d "$BASE" && ! -L "$BASE" && "$(stat -c '%u:%a' "$BASE")" == '0:700' ]] || {
  echo 'BLOCKED: private commercial release/profile is unavailable.' >&2; exit 1;
}
[[ -f "$SOURCE_OVERRIDE" && ! -L "$SOURCE_OVERRIDE" ]] || {
  echo 'BLOCKED: staged Qwen override is unavailable or is a symlink.' >&2; exit 1;
}
TMP=$(mktemp -d "$BASE/.qwen-stage.XXXXXXXX")
readonly TMP
cleanup_tmp() { rm -f -- "$TMP"/{overlay.yml,curl.conf,request.json,response.json}; rmdir -- "$TMP"; }
trap cleanup_tmp EXIT
stage_verified_override "$SOURCE_OVERRIDE" "$TMP/overlay.yml" || {
  echo 'BLOCKED: protected override copy SHA-256 mismatch.' >&2; exit 1;
}
[[ "$(getent group aba-llm | cut -d: -f3)" == "$QWEN_GID" ]] || {
  echo 'BLOCKED: aba-llm group ID changed; no files or containers changed.' >&2; exit 1;
}
/usr/bin/python3 -IB "$BASE/launch.py" status || {
  echo 'BLOCKED: existing private contour is not healthy; no files or containers changed.' >&2; exit 1;
}

echo 'STEP 2/7: verify host Qwen socket, admission lock, and secret source'
systemctl is-active --quiet aba-local-llm.service || {
  echo 'BLOCKED: local Qwen service is not active.' >&2; exit 1;
}
[[ -S /run/aba-local-llm/model.sock && -f /run/aba-local-llm/inference.lock &&
   -f "$SOURCE_KEY" && ! -L "$SOURCE_KEY" ]] || {
  echo 'BLOCKED: Qwen socket, lock, or key source is unavailable.' >&2; exit 1;
}
/usr/bin/python3 -I - "$QWEN_GID" "$SOURCE_KEY" <<'PY'
import os, re, stat, sys
gid, key_path = int(sys.argv[1]), sys.argv[2]
directory = os.lstat('/run/aba-local-llm')
sock = os.lstat('/run/aba-local-llm/model.sock')
lock = os.lstat('/run/aba-local-llm/inference.lock')
key = os.lstat(key_path)
if not stat.S_ISDIR(directory.st_mode) or directory.st_gid != gid or directory.st_mode & 0o027:
    raise SystemExit('BLOCKED: Qwen runtime directory ownership or permissions are unsafe.')
if not stat.S_ISSOCK(sock.st_mode) or sock.st_gid != gid or sock.st_mode & 0o007 or not sock.st_mode & 0o020:
    raise SystemExit('BLOCKED: Qwen socket group access is unsafe.')
if not stat.S_ISREG(lock.st_mode) or lock.st_gid != gid or lock.st_mode & 0o037 or not lock.st_mode & 0o040:
    raise SystemExit('BLOCKED: inference lock permissions are unsafe.')
if (not stat.S_ISREG(key.st_mode) or key.st_mode & 0o037 or
        not (key.st_mode & 0o400 or key.st_gid == gid and key.st_mode & 0o040) or
        not 1 <= key.st_size <= 256):
    raise SystemExit('BLOCKED: Qwen key source must be a private regular file.')
with open(key_path, 'rb') as f:
    if not re.fullmatch(rb'[0-9a-fA-F]{64}\n?', f.read()):
        raise SystemExit('BLOCKED: Qwen key source format is invalid.')
print('PASS: socket, lock, and key source permissions/formats')
PY

install -o root -g root -m 0600 "$SOURCE_KEY" "$TMP/curl.conf"
# Replace the private key file with curl's private config format without ever
# placing its value in argv, terminal output, logs, or the release tree.
/usr/bin/python3 -I - "$SOURCE_KEY" "$TMP/curl.conf" <<'PY'
import os, sys
with open(sys.argv[1], 'r', encoding='ascii') as f:
    key = f.read().strip()
with open(sys.argv[2], 'w', encoding='ascii') as f:
    f.write('header = "Authorization: Bearer ' + key + '"\n')
os.chmod(sys.argv[2], 0o600)
PY
cat >"$TMP/request.json" <<'JSON'
{"model":"qwen3-1.7b-q8-0","messages":[{"role":"user","content":"Ответь ровно этой строкой: ABA032_QWEN_LOCAL_OK"}],"max_completion_tokens":24,"temperature":0}
JSON
echo 'STEP 3/7: run a synthetic authenticated inference through the Unix socket'
curl --noproxy '*' --silent --show-error --fail --max-time 60 \
  --unix-socket /run/aba-local-llm/model.sock --config "$TMP/curl.conf" \
  -H 'Content-Type: application/json' --data-binary "@$TMP/request.json" \
  http://localhost/v1/chat/completions -o "$TMP/response.json" || {
    echo 'BLOCKED: local Qwen inference failed; worker was not changed.' >&2; exit 1;
  }
/usr/bin/python3 -I - "$TMP/response.json" <<'PY'
import json, sys
with open(sys.argv[1], encoding='utf-8') as f:
    value = json.load(f)
try:
    reply = value['choices'][0]['message']['content']
except (KeyError, IndexError, TypeError):
    raise SystemExit('BLOCKED: Qwen response did not match the chat completion contract.')
if not isinstance(reply, str) or not reply.strip() or len(reply) > 500:
    raise SystemExit('BLOCKED: Qwen returned an empty or oversized synthetic response.')
print('QWEN_SYNTHETIC_REPLY=' + ' '.join(reply.split()))
PY

echo 'STEP 4/7: snapshot non-worker containers and install only root/private files'
for spec in postgres:aba-commercial-postgres-1 api:aba-commercial-api-1 web:aba-commercial-web-1 proxy:aba-commercial-proxy-1 worker:aba-commercial-worker-1; do
  service=${spec%%:*}; name=${spec#*:}
  docker inspect --format '{{.Id}} {{.Image}}' "$name" >/dev/null || {
    echo "BLOCKED: expected private service $name is unavailable." >&2; exit 1;
  }
  [[ "$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}} {{index .Config.Labels "com.docker.compose.service"}}' "$name")" == "aba-commercial $service" ]] || {
    echo "BLOCKED: container $name is not owned by the expected Compose project/service." >&2; exit 1;
  }
done
readonly BASELINE="$(docker inspect --format '{{.Name}}={{.Id}} {{.Image}}' \
  aba-commercial-postgres-1 aba-commercial-api-1 aba-commercial-web-1 aba-commercial-proxy-1)"
[[ -d "$BASE/secrets" && ! -L "$BASE/secrets" && "$(stat -c '%u:%a' "$BASE/secrets")" == '0:700' ]] || {
  echo 'BLOCKED: commercial secrets directory must be root-owned mode 0700.' >&2; exit 1;
}
if [[ -e "$OVERRIDE" || -L "$OVERRIDE" ]]; then
  [[ -f "$OVERRIDE" && ! -L "$OVERRIDE" && "$(stat -c '%u:%a' "$OVERRIDE")" == '0:600' ]] &&
    printf '%s  %s\n' "$EXPECTED_OVERRIDE_SHA" "$OVERRIDE" | sha256sum --check --status || {
    echo 'BLOCKED: existing Qwen override differs; preserving it.' >&2; exit 1;
  }
else
  mv -T -- "$TMP/overlay.yml" "$OVERRIDE"
fi
if [[ -e "$KEY" || -L "$KEY" ]]; then
  [[ -f "$KEY" && ! -L "$KEY" ]] && cmp -s "$SOURCE_KEY" "$KEY" || {
    echo 'BLOCKED: existing commercial Qwen secret differs; preserving it.' >&2; exit 1;
  }
else
  install -o 10001 -g 10001 -m 0400 "$SOURCE_KEY" "$KEY"
fi
[[ "$(stat -c '%u:%g:%a' "$KEY")" == '10001:10001:400' ]] || {
  echo 'BLOCKED: commercial Qwen secret owner/mode is invalid.' >&2; exit 1;
}

export ABA_LOCAL_LLM_GID="$QWEN_GID"
BASE_DC=(docker compose --project-name "$PROJECT" --project-directory "$RELEASE/infrastructure/deployment" --env-file "$PROFILE" -f "$COMPOSE_FILE")
QWEN_DC=("${BASE_DC[@]}" -f "$OVERRIDE")
echo 'STEP 5/7: validate the effective Compose scope without printing configuration'
"${QWEN_DC[@]}" config --format json | /usr/bin/python3 -I -c '
import json, sys
c=json.load(sys.stdin); s=c.get("services", {}); w=s.get("worker", {}); e=w.get("environment", {})
if c.get("name") != "aba-commercial" or set(s) != {"postgres","api","worker","migrate","web","proxy"}:
    raise SystemExit("BLOCKED: unexpected Compose project/service set")
if set(c.get("networks",{})) != {"private"} or not c["networks"]["private"].get("internal"):
    raise SystemExit("BLOCKED: private internal network required")
if e.get("LLM_PROVIDER") != "qwen_local" or e.get("LLM_MODEL") != "qwen3-1.7b-q8-0" or e.get("ABA_LLM_APPROVED") != "true":
    raise SystemExit("BLOCKED: worker local-Qwen admission fields mismatch")
if any(e.get(k) != v for k,v in {"LLM_ENABLE_LIVE":"false","LLM_EXTERNAL_REQUESTS_AUTHORIZED":"false","LLM_KILL_SWITCH":"true","LLM_PLATFORM_BUDGET_MICRORUB":"0"}.items()):
    raise SystemExit("BLOCKED: external LLM or paid request controls are not closed")
if w.get("group_add") != ["987"]:
    raise SystemExit("BLOCKED: worker supplemental group mismatch")
mounts=w.get("volumes",[])
if len(mounts) != 1 or mounts[0].get("source") != "/run/aba-local-llm" or mounts[0].get("target") != "/run/aba-commercial-llm" or mounts[0].get("read_only") is not True:
    raise SystemExit("BLOCKED: worker must have exactly the read-only local socket mount")
if "llm_commercial_key" not in {x if isinstance(x,str) else x.get("source") for x in w.get("secrets",[])}:
    raise SystemExit("BLOCKED: worker key secret missing")
if c.get("secrets",{}).get("llm_commercial_key",{}).get("file") != "/srv/aba-commercial/secrets/llm_commercial_key":
    raise SystemExit("BLOCKED: commercial key source path mismatch")
for name, svc in s.items():
    if name != "worker" and (any(x.get("target")=="/run/aba-commercial-llm" for x in svc.get("volumes",[])) or "llm_commercial_key" in {x if isinstance(x,str) else x.get("source") for x in svc.get("secrets",[])}):
        raise SystemExit("BLOCKED: Qwen socket/key escaped worker scope")
if s["api"].get("environment",{}).get("LLM_PROVIDER") != "disabled":
    raise SystemExit("BLOCKED: API/external LLM must remain disabled")
print("PASS: exact private worker-only Qwen Compose scope")
' || { echo 'BLOCKED: Compose preflight failed; worker was not changed.' >&2; exit 1; }

readonly WORKER_ID="$(docker inspect --format '{{.Id}}' aba-commercial-worker-1)"
readonly WORKER_IMAGE="$(docker inspect --format '{{.Image}}' aba-commercial-worker-1)"
readonly WORKER_PROVIDER="$(docker inspect --format '{{range .Config.Env}}{{println .}}{{end}}' aba-commercial-worker-1 | sed -n 's/^LLM_PROVIDER=//p')"
rollback_worker() {
  echo 'ROLLBACK: restoring base worker profile with LLM_PROVIDER=disabled'
  "${BASE_DC[@]}" up -d --no-deps --pull never --wait --wait-timeout 120 worker || return 1
  docker inspect --format '{{range .Config.Env}}{{println .}}{{end}}' aba-commercial-worker-1 | grep -Fx 'LLM_PROVIDER=disabled' >/dev/null || return 1
  [[ "$(docker inspect --format '{{.Image}}' aba-commercial-worker-1)" == "$WORKER_IMAGE" ]] || return 1
  [[ "$(docker inspect --format '{{.Name}}={{.Id}} {{.Image}}' aba-commercial-postgres-1 aba-commercial-api-1 aba-commercial-web-1 aba-commercial-proxy-1)" == "$BASELINE" ]]
}
echo 'STEP 6/7: restart only worker and automatically roll back on any failed gate'
if ! ("${QWEN_DC[@]}" up -d --no-deps --pull never --wait --wait-timeout 120 worker &&
      docker inspect --format '{{.State.Running}} {{.State.Health.Status}}' aba-commercial-worker-1 | grep -Fx 'true healthy' >/dev/null &&
      docker inspect --format '{{range .Config.Env}}{{println .}}{{end}}' aba-commercial-worker-1 | grep -Fx 'LLM_PROVIDER=qwen_local' >/dev/null &&
      [[ "$(docker inspect --format '{{.Image}}' aba-commercial-worker-1)" == "$WORKER_IMAGE" ]] &&
      { [[ "$WORKER_PROVIDER" == 'qwen_local' ]] || [[ "$(docker inspect --format '{{.Id}}' aba-commercial-worker-1)" != "$WORKER_ID" ]]; } &&
      [[ "$(docker inspect --format '{{range .Mounts}}{{if eq .Destination "/run/aba-commercial-llm"}}{{.Source}} {{.RW}}{{end}}{{end}}' aba-commercial-worker-1)" == '/run/aba-local-llm false' ]] &&
      [[ "$(docker inspect --format '{{.Name}}={{.Id}} {{.Image}}' aba-commercial-postgres-1 aba-commercial-api-1 aba-commercial-web-1 aba-commercial-proxy-1)" == "$BASELINE" ]]); then
  rollback_worker || echo 'CRITICAL: automatic rollback could not be verified; keep public access closed.' >&2
  echo 'FAIL: Qwen worker activation gate failed; rollback attempted.' >&2
  exit 1
fi

echo 'STEP 7/7: verify private services and schema status'
if ! /usr/bin/python3 -IB "$BASE/launch.py" status; then
  rollback_worker || echo 'CRITICAL: automatic rollback could not be verified; keep public access closed.' >&2
  echo 'FAIL: private status gate failed; rollback attempted.' >&2
  exit 1
fi
echo 'PASS: worker is configured for local Qwen; no other container/image, schema, public route, or external LLM changed.'
echo 'NOTE: this script proves local socket inference and worker configuration/health, not seven-agent integration or client-dialogue acceptance.'
