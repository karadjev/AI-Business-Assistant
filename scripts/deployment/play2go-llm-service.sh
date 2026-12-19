#!/bin/bash
# Keep the already verified llama.cpp installation and the production release separate.
set -euo pipefail
umask 077

unit=aba-local-llm.service
root=/opt/avero-llm-qwen3-1.7b
installed=/etc/systemd/system/$unit
socket=/run/aba-local-llm/model.sock
unit_sha=bbd16910dd9a4841138b6c254f2b7dcb548b7734292509db0dc2ca104c9ef5bb
previous_unit_sha=9b993ffc8895f2858fd971f5421d28b01ee7834bb76854d1eb1d45f45a33c206
weights_sha=061b54daade076b5d3362dac252678d17da8c68f07560be70818cace6590cb1a
release_guard=/srv/aba/staging/active_release.py
action=${1:-}
[[ $EUID == 0 && $(uname -sm) == 'Linux x86_64' && -f /sys/fs/cgroup/cgroup.controllers ]]
[[ $action == preflight || $action == start || $action == check || $action == stop ]]
baseline() {
  python3 "$release_guard" check
  free -m
  vmstat 1 3
  docker stats --no-stream --format 'table {{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}\t{{.BlockIO}}'
  journalctl -k --since '-15 min' --grep 'oom|Out of memory|Killed process' --no-pager || [[ $? == 1 ]]
}
[[ $action != stop ]] || {
  # Only the reviewed local runtime belongs to this operator.
  [[ -f $installed && ! -L $installed ]]
  [[ $(sha256sum "$installed" | cut -d' ' -f1) == "$unit_sha" ]]
  [[ $(systemctl show "$unit" -p FragmentPath --value) == "$installed" ]]
  systemctl disable --now "$unit"
  python3 "$release_guard" check
  exit
}
if [[ $action != check ]]; then
  source_unit=${2:?path to reviewed aba-local-llm.service}
  [[ ${source_unit##*/} == "$unit" ]]
  [[ -f $source_unit && ! -L $source_unit && $(stat -c '%u' "$source_unit") == 0 ]]
  [[ $(sha256sum "$source_unit" | cut -d' ' -f1) == "$unit_sha" ]]
  grep -qw avx2 /proc/cpuinfo
  id aba-llm >/dev/null
  read -r runtime < "$root/runtime.path"
  [[ $runtime == "$root"/runtime*/llama-b12897/llama-server ]]
  [[ $(realpath -- "$runtime") == "$runtime" ]]
  [[ $(sha256sum "$runtime") == "$(cat "$root/runtime.sha256")" ]]
  printf '%s  %s\n' "$weights_sha" "$root/Qwen3-1.7B-Q8_0.gguf" | sha256sum --strict --status -c -
  cmp -s "$root/runtime.path" /etc/aba-local-llm/runtime.path
  runuser -u aba-llm -- test -r /etc/aba-local-llm/runtime.path
  runuser -u aba-llm -- test -x "$runtime"
  runuser -u aba-llm -- test -r "$root/Qwen3-1.7B-Q8_0.gguf"
  [[ -f $root/api.key && ! -L $root/api.key && $(stat -c '%u:%a' "$root/api.key") == 0:600 ]]
  grep -Eq '^[a-fA-F0-9]{64}$' "$root/api.key"
  systemd-analyze verify "$source_unit"
  awk '/^MemAvailable:/ {found=1; if ($2<6291456) exit 1} END {if(!found) exit 1}' /proc/meminfo
  had_unit=false
  fragment=$(systemctl show "$unit" -p FragmentPath --value)
  if [[ -e $installed || -L $installed ]]; then
    [[ -f $installed && ! -L $installed && $(stat -c '%u:%a' "$installed") == 0:644 ]]
    [[ $fragment == "$installed" ]]
    installed_sha=$(sha256sum "$installed" | cut -d' ' -f1)
    [[ $installed_sha == "$unit_sha" || $installed_sha == "$previous_unit_sha" ]]
    [[ $(systemctl show "$unit" -p ActiveState --value) == inactive ]]
    [[ $(systemctl show "$unit" -p UnitFileState --value) == disabled ]]
    had_unit=true
  else
    [[ -z $fragment ]]
  fi
  baseline
  if [[ $action == preflight ]]; then
    printf '%s\n' 'PASS runtime prerequisites and baseline'
    exit
  fi
  [[ ${3:-} == owner-go ]] || { printf '%s\n' 'Owner GO required' >&2; exit 1; }
  # Preserve only the known inactive unit. Replace atomically and restore it
  # on any failure, including a failed daemon-reload or operator interruption.
  work=$(mktemp -d /etc/systemd/system/.aba-local-llm.XXXXXX)
  rollback() {
    local status=$?
    trap - EXIT INT TERM
    if (( status != 0 )); then
      systemctl status "$unit" --no-pager --lines=0 >&2 || true
      if systemctl disable --now "$unit"; then
        if $had_unit; then
          mv -Tf -- "$work/previous" "$installed" || status=1
        else
          rm -f -- "$installed" || status=1
        fi
        systemctl daemon-reload || status=1
      else
        printf 'FAIL automatic stop. Backup retained at %s\n' "$work" >&2
        exit 1
      fi
      python3 "$release_guard" check || status=1
    fi
    if [[ -e $work/previous && $status != 0 ]]; then
      printf 'Previous unit retained at %s/previous\n' "$work" >&2
    else
      rm -f -- "$work/previous" "$work/candidate"
      rmdir -- "$work"
    fi
    exit "$status"
  }
  if $had_unit; then cp -p -- "$installed" "$work/previous"; fi
  install -o root -g root -m 0644 "$source_unit" "$work/candidate"
  trap rollback EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  mv -Tf -- "$work/candidate" "$installed"
  systemctl daemon-reload
  systemctl enable --now "$unit"
  bash "$0" check
  exit
fi
systemctl is-active --quiet "$unit"
test -S "$socket"
[[ $(curl --noproxy '*' --max-time 3 --unix-socket "$socket" -sS -o /dev/null -w '%{http_code}' http://localhost/v1/models) == 401 ]]
python3 - "$socket" "$root/api.key" <<'PYTHON'
import http.client
import json
from pathlib import Path
import socket
import sys
import time

class UnixHTTP(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.settimeout(self.timeout)
        self.sock.connect(sys.argv[1])

client = UnixHTTP("localhost", timeout=18)
started = time.monotonic()
client.request("POST", "/v1/chat/completions",
               body=json.dumps({"model": "qwen3-1.7b-q8-0", "messages": [
                   {"role": "user", "content": "Ответь одним словом: готов."}],
                   "temperature": 0, "max_completion_tokens": 8, "store": False}),
               headers={"Content-Type": "application/json",
                        "Authorization": "Bearer " + Path(sys.argv[2]).read_text().strip()})
response = client.getresponse()
data = json.load(response)
if response.status != 200 or not data["choices"][0]["message"]["content"].strip():
    raise SystemExit("FAIL local inference")
print(f"PASS one synthetic request, latency={time.monotonic()-started:.3f}s")
PYTHON
systemctl show "$unit" -p MemoryCurrent -p MemoryPeak -p MemorySwapCurrent -p CPUUsageNSec -p ControlGroup
group=$(systemctl show "$unit" -p ControlGroup --value)
awk '$1 ~ /^(oom|oom_kill|oom_group_kill)$/ && $2 { failed=1 } { print } END { exit failed }' "/sys/fs/cgroup${group}/memory.events"
[[ $(cat "/sys/fs/cgroup${group}/memory.swap.current") == 0 ]]
baseline
