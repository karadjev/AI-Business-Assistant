#!/usr/bin/env python3
"""Root-only, offline release rehearsal. No active stack mutations."""
import fcntl
import grp
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time
import uuid

sys.dont_write_bytecode = True
from common import validate
from deploy import containers, invoke, volume_name

UNIT = "aba-local-llm.service"
UNIT_PATH = Path("/run/systemd/system") / UNIT
SOCKET = "/run/aba-local-llm/model.sock"
ACTIVE_GUARD = "/srv/aba/staging/active_release.py"


def require(condition, reason):
    if not condition:
        raise ValueError(reason)


def protected(path, private=False):
    path = Path(path)
    require(path.is_absolute() and path.resolve() == path, "absolute canonical path required")
    for item in (path, *path.parents):
        info = item.lstat()
        require(info.st_uid == 0 and not info.st_mode & 0o022, "root-owned input required")
    require(path.is_file() and (not private or not path.stat().st_mode & 0o077), "private file required")
    return path


def release_path(path, expected):
    manifest = protected(Path(path) / "manifest.json")
    require(hashlib.sha256(manifest.read_bytes()).hexdigest() == expected, "release manifest checksum mismatch")
    return manifest.parent


def sql(base, statement, database="aba_stage"):
    return invoke(base + ["exec", "-T", "postgres", "psql", "-XqAt", "-U", "postgres", "-d", database,
                          "-v", "ON_ERROR_STOP=1"], data="BEGIN READ ONLY;\n" + statement + "\nROLLBACK;").strip()


def snapshot(base):
    return json.loads(sql(base, """
SELECT json_build_object('schema',(SELECT version FROM platform.service_metadata WHERE singleton),
 'goose',(SELECT max(version_id) FROM platform.goose_db_version WHERE is_applied),
 'orgs',(SELECT count(*) FROM platform.organizations),
 'orders',(SELECT count(*) FROM platform.orders),
 'messages',(SELECT count(*) FROM platform.messages),
 'forced',(SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
           WHERE n.nspname='platform' AND c.relrowsecurity AND c.relforcerowsecurity),
 'unforced',(SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
            WHERE n.nspname='platform' AND c.relrowsecurity AND NOT c.relforcerowsecurity),
 'restricted',(SELECT NOT (rolsuper OR rolbypassrls OR rolcreatedb OR rolcreaterole)
  AND NOT has_schema_privilege('aba_app','platform','CREATE')
  AND NOT pg_has_role('aba_app','aba_migrator','MEMBER') FROM pg_roles WHERE rolname='aba_app'));
"""))


def rls(base):
    # Create two fixtures only in the isolated clone and roll back all writes.
    query = r"""
BEGIN;
SELECT gen_random_uuid() AS person,gen_random_uuid() AS own,gen_random_uuid() AS foreign_org,
 encode(sha256(gen_random_uuid()::text::bytea),'hex') AS token \gset
INSERT INTO platform.users(id,email,password_hash,display_name,email_verified_at)
VALUES(:'person',:'person'||'@example.test','invalid-fixture-hash','Synthetic operator',now());
INSERT INTO platform.organizations(id,name,is_test) VALUES(:'own','Synthetic A',true),(:'foreign_org','Synthetic B',true);
INSERT INTO platform.organization_members(organization_id,user_id,role) VALUES(:'own',:'person','owner');
INSERT INTO platform.sessions(id,user_id,token_hash,csrf_hash,expires_at,idle_expires_at)
VALUES(gen_random_uuid(),:'person',decode(:'token','hex'),sha256('csrf'::bytea),now()+interval '5 minutes',now()+interval '5 minutes');
SET LOCAL ROLE aba_app;
SELECT count(*) FROM platform.organizations;
SET LOCAL app.session_hash TO :'token';
SET LOCAL app.organization_id TO :'own';
SELECT count(*) FROM platform.organizations;
SET LOCAL app.organization_id TO :'foreign_org';
SELECT count(*) FROM platform.organizations;
ROLLBACK;
"""
    output = invoke(base + ["exec", "-T", "postgres", "psql", "-XqAt", "-U", "postgres", "-d", "aba_stage",
                            "-v", "ON_ERROR_STOP=1"], data=query)
    require(output.strip() == "0\n1\n0", "RLS tenant isolation not demonstrated")


def queues(base):
    return json.loads(sql(base, """
SELECT json_build_object('agent',(SELECT count(*) FROM platform.agent_tasks WHERE status IN ('queued','running')),
 'tg_in',(SELECT count(*) FROM platform.telegram_inbox WHERE status IN ('pending','processing')),
 'tg_out',(SELECT count(*) FROM platform.telegram_outbox WHERE status IN ('pending','sending')),
 'wa_in',(SELECT count(*) FROM platform.channel_inbox WHERE status IN ('pending','processing')),
 'wa_out',(SELECT count(*) FROM platform.channel_outbox WHERE status IN ('pending','sending')));
"""))


def backup_args(release, env, project, archive):
    return [sys.executable, str(Path(__file__).with_name("backup.py")), "--release", str(release),
            "--env", str(env), "--project", project, "--archive", str(archive)]


def restore(candidate, env, archive, tag, temporary):
    project = "aba-private-restore-" + tag
    base, manifest = validate(candidate, env, project)
    cfg = json.loads(invoke(base + ["config", "--format", "json"]))
    volume = volume_name(cfg, project)
    require(set(cfg.get("volumes", {})) == {"database"}, "only the new database volume is permitted")
    require(all(mount.get("read_only") or (name == "postgres" and mount.get("type") == "volume"
                 and mount.get("source") == "database")
                for name, service in cfg["services"].items() for mount in service.get("volumes", [])),
            "unexpected writable rehearsal mount")
    require(volume == project + "_database", "unexpected rehearsal volume name")
    require(not invoke(["docker", "ps", "-aq", "--filter", f"label=com.docker.compose.project={project}"]).strip(),
            "rehearsal project already exists")
    require(not invoke(["docker", "volume", "ls", "-q", "--filter", f"name=^{volume}$"]).strip(),
            "rehearsal volume already exists")
    temporary.append(base)
    invoke(base + ["up", "-d", "--wait", "--wait-timeout", "90", "postgres"], timeout=120)
    invoke(backup_args(candidate, env, project, archive) + ["restore-rehearsal"], timeout=900)
    return base, manifest


def wait_ready(base):
    for _ in range(25):
        result = subprocess.run(base + ["exec", "-T", "api", "/app/healthcheck"], capture_output=True, timeout=5)
        if result.returncode == 0:
            try:
                invoke(base + ["exec", "-T", "worker", "/app/runtime-entrypoint", "worker-live"])
                return
            except ValueError:
                pass
        time.sleep(2)
    raise ValueError("isolated API/worker health failed")


def stats(base):
    ids = invoke(base + ["ps", "-q"]).split()
    return invoke(["docker", "stats", "--no-stream", "--format", "{{.Name}} {{.CPUPerc}} {{.MemUsage}}", *ids]).strip()


def synthetic_postgres(image, working):
    socket_dir = working / "db"
    socket_dir.mkdir()
    socket_dir.chmod(0o777)  # The root-owned parent limits access to the probe group.
    name = "aba-synthetic-pg-" + uuid.uuid4().hex[:12]
    invoke(["docker", "run", "-d", "--name", name, "--pull=never", "--network", "none",
            "--memory", "512m", "--cpus", "0.5", "--security-opt", "no-new-privileges:true",
            "--tmpfs", "/var/lib/postgresql:rw,size=256m",
            "--mount", f"type=bind,source={socket_dir},target=/aba-db",
            "-e", "POSTGRES_HOST_AUTH_METHOD=trust", "-e", "POSTGRES_DB=aba_test",
            "-e", "PGHOST=/aba-db", image, "postgres", "-c", "listen_addresses=",
            "-c", "unix_socket_directories=/aba-db"])
    return name, socket_dir


def prepare_synthetic_postgres(name, socket_dir):
    for _ in range(40):
        readiness = subprocess.run(["docker", "exec", name, "pg_isready", "-h", "/aba-db", "-d", "aba_test"],
                                   capture_output=True, timeout=5)
        if readiness.returncode == 0 and (socket_dir / ".s.PGSQL.5432").exists():
            # The entrypoint starts a temporary server while initializing.
            if invoke(["docker", "exec", name, "cat", "/proc/1/comm"]).strip() == "postgres":
                break
        time.sleep(1)
    else:
        raise ValueError("synthetic PostgreSQL failed readiness")
    init = protected("/opt/aba-release-qa/init.sh")
    invoke(["docker", "exec", "-i", "-e", "APP_DB_PASSWORD=synthetic_probe_app",
            "-e", "MIGRATOR_DB_PASSWORD=synthetic_probe_migrator", "-e", "POSTGRES_USER=postgres",
            name, "sh"], data=init.read_text())
    dsn = f"postgresql://aba_migrator@postgres/aba_test?host={socket_dir}&sslmode=disable"
    invoke(["/usr/bin/env", "MIGRATION_DATABASE_URL=" + dsn, "/opt/aba-release-qa/bin/migrate", "up"], timeout=120)


def model_check(config, active, expected, postgres_image, unit_state, evidence):
    free = int(next(line.split()[1] for line in Path("/proc/meminfo").read_text().splitlines()
                    if line.startswith("MemAvailable:")))
    require(free >= 6 * 1024**2, "insufficient available RAM for the isolated model probe")
    unit_source = protected(config["unit"])
    probe = protected(config["synthetic_smoke"])
    runtime_dir = Path("/opt/avero-llm-qwen3-1.7b")
    binary = protected((runtime_dir / "runtime.path").read_text().strip())
    require(binary.is_relative_to(runtime_dir), "unexpected model runtime location")
    require(invoke(["sha256sum", str(binary)]).strip() == (runtime_dir / "runtime.sha256").read_text().strip(),
            "model runtime checksum mismatch")
    weights = protected(runtime_dir / "Qwen3-1.7B-Q8_0.gguf")
    require(invoke(["sha256sum", str(weights)]).split()[0] ==
            "061b54daade076b5d3362dac252678d17da8c68f07560be70818cace6590cb1a", "model checksum mismatch")
    require(Path("/etc/aba-local-llm/runtime.path").is_file() and
            protected("/etc/aba-local-llm/runtime.path").read_text().strip() == str(binary), "install the verified runtime path")
    require(not UNIT_PATH.exists() and not Path(SOCKET).parent.exists(), "temporary model resources already exist")
    fragment = invoke(["systemctl", "show", UNIT, "-p", "FragmentPath", "--value"]).strip()
    require(not fragment, "existing model unit must be managed separately")
    invoke(["systemd-analyze", "verify", str(unit_source)])
    unit_content = unit_source.read_bytes()
    require(unit_content.count(b"RuntimeDirectoryPreserve=yes") == 1, "unexpected model unit")
    with UNIT_PATH.open("xb") as file:
        unit_state["installed"] = True
        file.write(unit_content.replace(b"RuntimeDirectoryPreserve=yes", b"RuntimeDirectoryPreserve=no"))
    invoke(["systemctl", "daemon-reload"])
    invoke(["systemctl", "start", UNIT], timeout=60)
    unauth = invoke(["curl", "--max-time", "3", "--unix-socket", SOCKET, "-sS", "-o", "/dev/null",
                     "-w", "%{http_code}", "http://localhost/v1/models"])
    require(unauth == "401", "model socket admits unauthenticated inference")
    # The synthetic fixture must supply clean aba_test and exercise actual
    # API and worker requests. It runs without a host network or Docker access.
    require(re.fullmatch(r"[a-z_][a-z0-9_-]*", config["synthetic_user"]), "invalid synthetic service user")
    require(invoke(["id", "-u", config["synthetic_user"]]).strip() != "0", "synthetic job must be unprivileged")
    probe_unit = "aba-local-llm-probe-" + uuid.uuid4().hex[:12] + ".service"
    scratch = Path(tempfile.mkdtemp(prefix="aba-llm-probe-", dir="/run"))
    unit_state["scratch"] = scratch
    os.chown(scratch, 0, grp.getgrnam("aba-llm").gr_gid)
    scratch.chmod(0o750)
    pg, socket_dir = synthetic_postgres(postgres_image, scratch)
    unit_state["postgres"] = pg
    prepare_synthetic_postgres(pg, socket_dir)
    probe_args = ["systemd-run", "--unit=" + probe_unit, "--wait", "--pipe", "--collect", "-p", "PrivateNetwork=yes",
                  "-p", "ProtectSystem=strict", "-p", "ProtectHome=yes", "-p", "PrivateTmp=yes",
                  "-p", "NoNewPrivileges=yes", "-p", "RuntimeMaxSec=180",
                  "-p", "InaccessiblePaths=-/run/docker.sock -/srv/aba",
                  "-p", "MemoryMax=1536M", "-p", "CPUQuota=100%", "-p", "User=" + config["synthetic_user"],
                  "-p", "LoadCredential=inference-key:/opt/avero-llm-qwen3-1.7b/api.key",
                  "-p", "SupplementaryGroups=aba-llm", f"--setenv=LLM_LOCAL_SOCKET={SOCKET}",
                  f"--setenv=ABA_SYNTHETIC_PG_SOCKET={socket_dir}",
                  str(probe)]
    with (evidence / "synthetic.log").open("x") as log:
        proc = subprocess.Popen(probe_args, stdout=log, stderr=subprocess.STDOUT)
        try:
            print("Active containers during synthetic model probe")
            print(stats(active))
            require(proc.wait(timeout=200) == 0, "synthetic API/worker probe failed")
        finally:
            if proc.poll() is None:
                invoke(["systemctl", "stop", probe_unit], timeout=25)
                proc.wait(timeout=10)
    markers = (evidence / "synthetic.log").read_text().splitlines()
    require({"PASS API LLM", "PASS WORKER LLM", "PASS TENANT ISOLATION"}.issubset(markers),
            "synthetic probe lacked required evidence")
    group = invoke(["systemctl", "show", UNIT, "-p", "ControlGroup", "--value"]).strip()
    require(group == "/system.slice/" + UNIT, "unexpected model cgroup")
    cgroup = Path("/sys/fs/cgroup") / group.lstrip("/")
    quota, period = map(int, (cgroup / "cpu.max").read_text().split())
    require(quota <= 2 * period and int((cgroup / "memory.max").read_text()) == 4 * 1024**3
            and (cgroup / "memory.swap.max").read_text().strip() == "0", "model resource limits differ")
    events = dict(line.split() for line in (cgroup / "memory.events").read_text().splitlines())
    peak = int((cgroup / "memory.peak").read_text())
    require(all(int(events.get(key, 0)) == 0 for key in ("oom", "oom_kill", "oom_group_kill")) and
            int((cgroup / "memory.swap.current").read_text()) == 0 and peak <= 4 * 1024**3, "OOM, swap or RAM limit failed")
    print(f"Model peak memory {peak} bytes")
    print((cgroup / "cpu.stat").read_text().strip())
    containers(active, expected)
    invoke(active + ["exec", "-T", "api", "/app/healthcheck"])


def run(config_path):
    require(os.geteuid() == 0, "root shell required")
    config = json.loads(protected(config_path, private=True).read_text())
    active_cfg = config["active"]
    active_project = active_cfg["project"]
    active_release = release_path(active_cfg["release"], active_cfg["manifest_sha256"])
    active_env = protected(active_cfg["env"], private=True)
    override = protected(active_cfg["override"])
    candidate = release_path(config["candidate_release"], config["candidate_manifest_sha256"])
    env = protected(config["candidate_env"], private=True)
    require(candidate != active_release and env != active_env, "candidate must use separate release and environment")
    protected(config["synthetic_smoke"])
    protected(config["unit"])
    bundle = Path("/opt/aba-release-qa")
    for relative in ("bin/api", "bin/worker", "bin/migrate", "bin/browserfixture",
                     "init.sh", "paydadosh.tsv", "play2go-api-probe.py"):
        protected(bundle / relative)
    invoke([sys.executable, str(protected(ACTIVE_GUARD)), "check"])
    active, manifest = validate(active_release, active_env, active_project, override, active_cfg["volume"])
    containers(active, manifest["images"])
    active_pg = invoke(active + ["ps", "-q", "postgres"]).strip()
    mounts = json.loads(invoke(["docker", "inspect", "--format", "{{json .Mounts}}", active_pg]))
    require(any(m.get("Name") == active_cfg["volume"] and m.get("Destination") == "/var/lib/postgresql"
                for m in mounts), "active PostgreSQL mount differs from recorded volume")
    before = snapshot(active)
    require(before["schema"] == before["goose"] == manifest["database_schema"], "active schema drift")
    require(before["restricted"] and before["forced"] > 0 and not before["unforced"], "active tenant protection drift")
    print(f"Active revision {manifest['release']} and schema {before['schema']}")
    print("Active container baseline")
    print(stats(active))

    parent = Path("/var/backups")
    evidence = Path(tempfile.mkdtemp(prefix="aba-release-rehearsal-", dir=parent))
    print(f"Private evidence {evidence}", flush=True)
    archive = evidence / "active.dump"
    # The active role is used only by the existing snapshot tool.
    invoke(backup_args(active_release, active_env, active_project, archive) +
           ["backup", "--compose-override", str(override), "--expected-volume", active_cfg["volume"]], timeout=900)
    with archive.open("rb") as file:
        digest = hashlib.file_digest(file, "sha256").hexdigest()
    require(digest == archive.with_suffix(".dump.sha256").read_text().strip(), "backup checksum mismatch")
    print(f"Archive SHA-256 {digest}", flush=True)
    temporary = []
    unit_state = {"installed": False}
    tag = uuid.uuid4().hex[:12]
    try:
        base, selected = restore(candidate, env, archive, tag, temporary)
        restored = snapshot(base)
        require(restored["schema"] == before["schema"] and restored["goose"] == before["goose"]
                and restored["restricted"] and restored["unforced"] == 0, "restored source schema/RLS invalid")
        invoke(base + ["run", "--rm", "--no-deps", "-T", "migrate"], timeout=180)
        migrated = snapshot(base)
        target = selected["database_schema"]
        require(migrated["schema"] == migrated["goose"] == target >= restored["schema"]
                and migrated["unforced"] == 0 and migrated["restricted"] and migrated["forced"] >= restored["forced"],
                "candidate migration/RLS did not match manifest")
        require(all(migrated[key] == restored[key] for key in ("orgs", "orders", "messages")),
                "migration changed protected row counts")
        rls(base)
        print(f"Restored schema {restored['schema']}, upgraded schema {target}, tenant isolation PASS")
        print(f"Restored queue counts {queues(base)}")
        invoke(base + ["up", "-d", "--no-deps", "mailpit", "api", "worker"], timeout=90)
        wait_ready(base)
        print(f"Isolated API/worker ready, queue counts {queues(base)}")
        invoke(base + ["down", "-v"], timeout=90)
        temporary.remove(base)

        rollback, _ = restore(candidate, env, archive, tag + "-rollback", temporary)
        require(snapshot(rollback) == restored, "fresh rollback restore differs from original snapshot")
        print("Rollback data restore PASS")
        invoke(rollback + ["down", "-v"], timeout=90)
        temporary.remove(rollback)
        model_check(config, active, manifest["images"], selected["images"]["postgres"], unit_state, evidence)
    finally:
        cleanup_failed = False
        cleanup = []
        if unit_state["installed"]:
            cleanup.append(["systemctl", "stop", UNIT])
        if "postgres" in unit_state:
            cleanup.append(["docker", "stop", "-t", "10", unit_state["postgres"]])
            cleanup.append(["docker", "rm", "-f", unit_state["postgres"]])
        cleanup.extend(base + ["down", "-v"] for base in reversed(temporary))
        for command in cleanup:
            try:
                invoke(command, timeout=90)
            except (ValueError, OSError, subprocess.SubprocessError):
                cleanup_failed = True
        if "scratch" in unit_state and not cleanup_failed:
            shutil.rmtree(unit_state["scratch"])
        if unit_state["installed"]:
            UNIT_PATH.unlink(missing_ok=True)
            invoke(["systemctl", "daemon-reload"])
        require(not cleanup_failed, "temporary resource cleanup incomplete; inspect the rehearsal only")
    print("Server rehearsal PASS")


def interrupt(signum, _frame):
    raise SystemExit(128 + signum)


if __name__ == "__main__":
    os.umask(0o077)
    signal.signal(signal.SIGTERM, interrupt)
    try:
        require(len(sys.argv) <= 2, "provide at most one configuration path")
        with Path("/run/aba-release-rehearsal.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            run(sys.argv[1] if len(sys.argv) == 2 else "/root/aba-rehearsal.json")
    except (ValueError, KeyError, OSError, subprocess.SubprocessError) as err:
        # Docker failures may contain credentials. Only the safe error type is shown.
        print("FAIL " + (str(err) if type(err) is ValueError else type(err).__name__), file=sys.stderr)
        sys.exit(1)
