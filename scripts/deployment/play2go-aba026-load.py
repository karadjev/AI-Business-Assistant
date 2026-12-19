#!/usr/bin/env python3
"""Measure a pre-provisioned, network-isolated ABA-026 test stack."""
import concurrent.futures
import json
import math
import os
from pathlib import Path
import statistics
import subprocess
import sys
import threading
import time
import urllib.parse
import uuid


def call(args):
    return subprocess.check_output(args, timeout=8, text=True).strip()


def cgroup(path):
    counters = dict(line.split() for line in (path / "memory.events").read_text().splitlines())
    cpu = dict(line.split() for line in (path / "cpu.stat").read_text().splitlines())
    return {
        "oom": sum(int(counters.get(key, 0)) for key in ("oom", "oom_kill", "oom_group_kill")),
        "swap": int((path / "memory.swap.current").read_text()),
        "ram": int((path / "memory.current").read_text()),
        "cpu_usec": int(cpu["usage_usec"]),
    }


def run(config_file):
    import http.client
    import socket

    config = json.loads(config_file.read_text())
    if os.geteuid() == 0 or os.environ.get("ABA026_LOAD_APPROVED") != "1":
        raise RuntimeError("Run as the isolated QA service user after Owner GO")
    if set(os.listdir("/sys/class/net")) != {"lo"}:
        raise RuntimeError("Private network namespace required")
    base = urllib.parse.urlsplit(config["base"])
    if base.scheme != "http" or base.hostname != "127.0.0.1" or not base.port or base.path or base.username or base.query or base.fragment:
        raise RuntimeError("Invalid isolated API endpoint")
    dsn = urllib.parse.urlsplit(os.environ["DATABASE_URL"])
    pg_host = urllib.parse.parse_qs(dsn.query).get("host", [""])[0]
    if dsn.path != "/aba_test" or dsn.username != "aba_app" or not Path(pg_host).is_relative_to("/run/aba026-qa"):
        raise RuntimeError("Isolated aba_test database required")
    if call(["psql", os.environ["DATABASE_URL"], "-XAtqc", "SELECT marker FROM platform.test_safety"]) != "aba-synthetic-isolated":
        raise RuntimeError("Synthetic DB marker required")
    group = Path(config["model_cgroup"])
    if not group.resolve().is_relative_to("/sys/fs/cgroup"):
        raise RuntimeError("Invalid model cgroup")
    token = (Path(os.environ["CREDENTIALS_DIRECTORY"]) / "synthetic-session").read_text().strip()
    csrf = (Path(os.environ["CREDENTIALS_DIRECTORY"]) / "synthetic-csrf").read_text().strip()
    org = str(uuid.UUID(config["organization"]))
    headers = {"Origin": config["base"], "Content-Type": "application/json",
               "Cookie": f"aba_session={token}; aba_csrf={csrf}", "X-CSRF-Token": csrf}
    root = f"/api/v1/organizations/{org}"
    worker = int(config["worker_pid"])
    if worker <= 1:
        raise RuntimeError("Invalid isolated worker PID")

    def request(path, body=None, timeout=20):
        connection = http.client.HTTPConnection("127.0.0.1", base.port, timeout=timeout)
        started = time.monotonic()
        try:
            connection.request("POST" if body is not None else "GET", path,
                               None if body is None else json.dumps(body), headers)
            reply = connection.getresponse()
            raw = reply.read()
            return reply.status, json.loads(raw) if raw else {}, (time.monotonic()-started)*1000
        finally:
            connection.close()

    baseline = cgroup(group)
    readiness_file = Path("/run/aba026-qa/production-heartbeat")
    heartbeat_max_age = 2.0

    def production_healthy():
        # Root monitor updates this root-owned file only while the production
        # readiness, API latency, worker and PostgreSQL checks pass.
        st = readiness_file.stat()
        if st.st_uid != 0 or st.st_mode & 0o022 or not 0 <= time.time() - st.st_mtime <= heartbeat_max_age:
            raise RuntimeError("Production monitor missing or stale")
    headroom = int(config.get("min_available_kib", 2 * 1024**2))
    health_limit = float(config.get("max_readiness_ms", 250))
    if headroom < 2 * 1024**2 or not 0 < health_limit <= 250:
        raise RuntimeError("Safety thresholds outside limits")

    def healthy():
        production_healthy()
        fields = dict(line.split(":", 1) for line in Path("/proc/meminfo").read_text().splitlines())
        if int(fields["MemAvailable"].split()[0]) < headroom:
            raise RuntimeError("RAM headroom below guard")
        state = cgroup(group)
        if state["oom"] != baseline["oom"] or state["swap"] or state["ram"] >= 4 * 1024**3:
            raise RuntimeError("Model exceeded a resource guard")
        os.kill(worker, 0)
        code, _, elapsed = request("/health/ready", timeout=1)
        if code != 200 or elapsed > health_limit:
            raise RuntimeError("API/DB readiness guard triggered")
        return state, elapsed

    # Operator supplies 16 distinct conversations, prepared beforehand with the
    # existing fixture runner, one set per variant. Reuse them across steps.
    seen = set()
    for kind in ("faq", "model"):
        variant = config[kind]
        ids = [str(uuid.UUID(i)) for i in variant["conversations"]]
        if len(set(ids)) != 8 or seen.intersection(ids):
            raise RuntimeError("Eight separate conversations required per variant")
        seen.update(ids)
        if not variant["text"].strip() or not variant["expected_reply"].strip():
            raise RuntimeError("Synthetic prompt and expected answer required")
        for concurrency in (1, 2, 4, 8):
            begin, initial_health = healthy()
            stop = threading.Event()
            guard_failures, samples = [], [(begin, initial_health)]

            def monitor():
                while not stop.wait(0.35):
                    try:
                        samples.append(healthy())
                    except (OSError, ValueError, RuntimeError) as err:
                        guard_failures.append(type(err).__name__)
                        stop.set()

            def send(conv):
                if stop.is_set():
                    return "guard", None
                try:
                    code, response, latency = request(root + f"/conversations/{conv}/messages",
                                                      {"text": variant["text"], "idempotency_key": str(uuid.uuid4())})
                except (TimeoutError, socket.timeout):
                    return "timeout", None
                except (OSError, ValueError, http.client.HTTPException):
                    return "error", None
                last = response.get("messages", [{}])[-1] if response.get("messages") else {}
                data = last.get("data") or {}
                success = (code == 200 and last.get("role") == "assistant" and
                           last.get("content") == variant["expected_reply"] and
                           (data.get("local") is True if kind == "model" else bool(data.get("knowledge_entry_id"))))
                return "ok" if success else "error", latency

            observer = threading.Thread(target=monitor)
            observer.start()
            started = time.monotonic()
            try:
                with concurrent.futures.ThreadPoolExecutor(concurrency) as executor:
                    results = list(executor.map(send, ids[:concurrency]))
            finally:
                stop.set()
                observer.join()
            seconds = time.monotonic() - started
            final, final_health = healthy()
            samples.append((final, final_health))
            latency = sorted(value for _, value in results if value is not None)
            successes = sum(status == "ok" for status, _ in results)
            print(json.dumps({
                "variant": kind, "clients": concurrency, "ok": successes,
                "errors": sum(status == "error" for status, _ in results),
                "timeouts": sum(status == "timeout" for status, _ in results),
                "p50_ms": statistics.median(latency) if latency else None,
                "p95_ms": latency[math.ceil(0.95 * len(latency)) - 1] if latency else None,
                "answered_per_second": successes / seconds,
                "api_ready_peak_ms": max(value for _, value in samples),
                "model_peak_sample_mib": max(s["ram"] for s, _ in samples) // 1024**2,
                "model_cpu_percent": (final["cpu_usec"] - begin["cpu_usec"]) / (seconds * 10000),
                "swap_bytes": final["swap"], "oom_events": final["oom"] - begin["oom"],
                "queue_wait_ms": None, "generation_tokens_per_second": None,
                "guard_tripped": bool(guard_failures),
            }), flush=True)
            if guard_failures or successes != concurrency:
                raise RuntimeError("Step failed; higher concurrency cancelled")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("Usage: play2go-aba026-load.py fixture.json")
    try:
        run(Path(sys.argv[1]))
    except (OSError, ValueError, KeyError, RuntimeError, subprocess.SubprocessError) as exc:
        # Do not log DSNs, credentials, or raw HTTP payloads.
        raise SystemExit("STOP " + str(exc) if type(exc) is RuntimeError else "STOP " + type(exc).__name__)
