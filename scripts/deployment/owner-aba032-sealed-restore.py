#!/usr/bin/env python3
"""Seal on Play2Go as root. Verify and restore on the owner's Mac only."""
import argparse
import contextlib
import datetime
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import stat
import subprocess
import sys
import tempfile
import time

BASE = Path("/srv/aba-commercial")
INBOX = Path("/home/aba-admin/aba032")
CERT_SHA = "5f74eb459dfbe4870ce744b2a12165f9f6729c63f8105a62430794515eb6d452"
PG_IMAGE = "sha256:d7ce20c245ea81046b32db40a4c02db9d0cfd42a14de254f2c327e1be496036c"
DB = "aba_commercial"
ROOT_DOCKER = ["/usr/bin/docker", "--host", "unix:///var/run/docker.sock"]
READ_ONLY = "PGOPTIONS=-c default_transaction_read_only=on"
FILES = ("archive.cms", "SHA256.json", "recipient.pem")
SHA = re.compile(r"[0-9a-f]{64}")
CID = re.compile(r"[0-9a-f]{64}")
NAME = re.compile(r"sealed57-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{12}")
CHECK_SQL = """SELECT json_build_object(
 'database',current_database(), 'schema',(SELECT version FROM platform.service_metadata WHERE singleton),
 'goose',(SELECT max(version_id) FROM platform.goose_db_version WHERE is_applied),
 'forced_rls',(SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
  WHERE n.nspname='platform' AND c.relrowsecurity AND c.relforcerowsecurity),
 'billing_rls',(SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
  WHERE n.nspname='platform' AND c.relrowsecurity AND c.relforcerowsecurity AND c.relname IN
    ('organizations','agent_invoices','agent_invoice_lines','commercial_ai_approval','agent_tasks')))"""


def require(ok, message):
    if not ok:
        raise ValueError(message)


def invoke(args, *, data=None, source=None, timeout=60):
    call = subprocess.run(args, input=data, stdin=source, stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL, timeout=timeout)
    require(call.returncode == 0, "subprocess failed: " + Path(args[0]).name)
    return call.stdout


def digest(path):
    sha = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            sha.update(chunk)
    return sha.hexdigest()


def regular(path, private=False):
    mode = path.lstat().st_mode
    require(stat.S_ISREG(mode) and (not private or mode & 0o077 == 0),
            "regular file with expected access required: " + path.name)


def docker_inspect(docker, ident):
    return json.loads(invoke(docker + ["inspect", "--type", "container", ident]))[0]


def check_db(docker, container, read_only=False):
    env = ["--env", READ_ONLY] if read_only else []
    state = json.loads(invoke(docker + ["exec", *env, "-u", "postgres", container, "psql", "-XAt",
                                       "-v", "ON_ERROR_STOP=1", "-d", DB, "-c", CHECK_SQL]))
    require(state["database"] == DB and state["schema"] == state["goose"] == 57
            and state["forced_rls"] > 0 and state["billing_rls"] == 5,
            "expected commercial schema 57 and FORCE RLS")
    return state


def identify_source():
    rows = invoke(ROOT_DOCKER + ["ps", "--no-trunc", "--quiet",
                                "--filter", "label=com.docker.compose.project=aba-commercial",
                                "--filter", "label=com.docker.compose.service=postgres"]).decode().split()
    require(len(rows) == 1 and CID.fullmatch(rows[0]), "expected one running commercial postgres")
    ident = rows[0]
    row = docker_inspect(ROOT_DOCKER, ident)
    require(row["Id"] == ident and row["Image"] == PG_IMAGE and row["State"]["Health"]["Status"] == "healthy",
            "source identity, pinned image or health mismatch")
    mounts = [m for m in row["Mounts"] if m["Destination"] == "/var/lib/postgresql"]
    require(len(mounts) == 1 and mounts[0].get("Name") == "aba-commercial_database"
            and mounts[0]["Type"] == "volume", "commercial postgres volume mismatch")
    return ident


def seal_stream(dump_command, openssl, certificate, target):
    sha = hashlib.sha256()
    with target.open("xb") as sink, contextlib.ExitStack() as stack:
        dump = subprocess.Popen(dump_command, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        stack.callback(stop, dump)
        encrypt = subprocess.Popen([openssl, "cms", "-encrypt", "-binary", "-aes-256-gcm",
                                    "-outform", "DER", str(certificate)], stdin=subprocess.PIPE, stdout=sink,
                                   stderr=subprocess.DEVNULL)
        stack.callback(stop, encrypt)
        with dump.stdout, encrypt.stdin:
            for chunk in iter(lambda: dump.stdout.read(1024 * 1024), b""):
                sha.update(chunk)
                encrypt.stdin.write(chunk)
        require(dump.wait(timeout=30) == 0 and encrypt.wait(timeout=60) == 0,
                "dump or authenticated encryption failed")
        sink.flush()
        os.fsync(sink.fileno())
    require(target.stat().st_size > 1024, "incomplete encrypted archive")
    invoke([openssl, "cms", "-cmsout", "-inform", "DER", "-in", str(target), "-out", os.devnull])
    return sha.hexdigest()


def stop(process):
    if process.poll() is None:
        process.kill()
        process.wait()


def export(directory, name):
    # All operations in the aba-admin writable tree run as aba-admin.
    runuser = ["/usr/sbin/runuser", "-u", "aba-admin", "--", "/bin/sh", "-ec"]
    invoke(runuser + ['umask 077; test -d "$1" && test ! -L "$1"; mkdir -m 0700 -- "$1/$2"',
                      "sh", str(INBOX), name])
    for filename in FILES:
        with (directory / filename).open("rb") as source:
            invoke(runuser + ['umask 077; set -C; cat > "$1"', "sh", str(INBOX / name / filename)],
                   source=source, timeout=900)
    return INBOX / name


def seal():
    import fcntl

    require(sys.platform.startswith("linux") and os.geteuid() == 0, "run seal as root in Play2Go VNC")
    require(BASE.is_dir() and not BASE.is_symlink() and BASE.stat().st_uid == 0
            and BASE.stat().st_mode & 0o077 == 0, "commercial base is not root-private")
    run_name = "sealed57-" + datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%dT%H%M%SZ") + "-" + secrets.token_hex(6)
    with (BASE / "lock").open("a") as backup_lock, Path("/run/lock/aba032-qwen-private-enable.lock").open("a") as update_lock:
        for lock in (backup_lock, update_lock):
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        ident = identify_source()
        state = check_db(ROOT_DOCKER, ident, read_only=True)
        recipient = BASE / "recipient.pem"
        regular(recipient, private=True)
        directory = BASE / run_name
        directory.mkdir(mode=0o700)
        certificate = directory / "recipient.pem"
        with certificate.open("xb") as dest:
            dest.write(recipient.read_bytes())
        require(digest(certificate) == CERT_SHA, "certificate pin mismatch")
        invoke(["/usr/bin/openssl", "x509", "-in", str(certificate), "-checkend", "86400", "-noout"])
        print("PASS commercial postgres schema 57, FORCE RLS and recipient pin", flush=True)
        target = directory / "archive.cms"
        source_sha = seal_stream(
            ["/usr/bin/timeout", "900", *ROOT_DOCKER, "exec", "--env", READ_ONLY, "-u", "postgres",
             ident, "pg_dump", "--lock-wait-timeout=5s", "-Fc", "-d", DB],
            "/usr/bin/openssl", certificate, target)
        require(identify_source() == ident and check_db(ROOT_DOCKER, ident, read_only=True) == state,
                "source changed during dump")
        metadata = directory / "SHA256.json"
        with metadata.open("x", encoding="utf-8") as file:
            json.dump({"version": 1, "run": run_name, "cipher": "AES-256-GCM", "source_sha256": source_sha,
                       "ciphertext_sha256": digest(target), "recipient_sha256": CERT_SHA,
                       "postgres_image": PG_IMAGE, "database_checks": state}, file, indent=2)
            file.write("\n")
        pinned = digest(metadata)
        target_dir = export(directory, run_name)
        print("SEALED", target_dir, flush=True)
        print("METADATA SHA256", pinned, flush=True)
        print("SOURCE SHA256", source_sha, flush=True)
        print("CIPHERTEXT SHA256", digest(target), flush=True)


def check_bundle(bundle, metadata_sha):
    require(SHA.fullmatch(metadata_sha), "expected metadata SHA-256 from trusted VNC output")
    for filename in FILES:
        regular(bundle / filename)
    manifest = bundle / "SHA256.json"
    require(manifest.stat().st_size <= 8192 and digest(manifest) == metadata_sha, "metadata checksum mismatch")
    record = json.loads(manifest.read_text())
    require(record["version"] == 1 and NAME.fullmatch(record["run"]) and record["cipher"] == "AES-256-GCM"
            and all(SHA.fullmatch(record[name]) for name in ("source_sha256", "ciphertext_sha256"))
            and record["postgres_image"] == PG_IMAGE and record["recipient_sha256"] == CERT_SHA,
            "unexpected metadata")
    require(digest(bundle / "recipient.pem") == CERT_SHA, "recipient certificate checksum mismatch")
    require(digest(bundle / "archive.cms") == record["ciphertext_sha256"], "ciphertext checksum mismatch")
    return record


def mac_docker():
    resolved = json.loads(invoke(["docker", "context", "inspect", "--format", "{{json .Endpoints.docker.Host}}"]))
    require(re.fullmatch(r"unix:///(?:var/run/docker\.sock|Users/[^/]+/\.docker/run/docker\.sock)", resolved),
            "expected a local Mac Docker context")
    # --host cannot be overridden by inherited Docker context variables.
    return ["/usr/bin/env", "-u", "DOCKER_CONTEXT", "-u", "DOCKER_HOST", "docker", "--host", resolved]


def restore_database(docker, dump, expected):
    require(invoke(docker + ["image", "inspect", "--format", "{{.Id}} {{.Os}}/{{.Architecture}}", PG_IMAGE])
            .decode().strip() == PG_IMAGE + " linux/amd64", "pinned PostgreSQL image unavailable locally")
    # Trust applies only inside this dedicated container with no network.
    ident = invoke(docker + ["run", "--rm", "-d", "--network", "none", "--pull", "never",
                            "--platform", "linux/amd64", "--security-opt", "no-new-privileges",
                            "--mount", "type=volume,destination=/var/lib/postgresql",
                            "-e", "POSTGRES_HOST_AUTH_METHOD=trust", "-e", "POSTGRES_DB=" + DB, PG_IMAGE])
    container = ident.decode().strip()
    require(CID.fullmatch(container), "unexpected restore container ID")
    volume = None
    try:
        row = docker_inspect(docker, container)
        require(row["Image"] == PG_IMAGE and row["HostConfig"]["NetworkMode"] == "none"
                and not row["HostConfig"].get("PortBindings"), "restore container isolation mismatch")
        mounts = row["Mounts"]
        require(len(mounts) == 1 and mounts[0]["Type"] == "volume"
                and mounts[0]["Destination"] == "/var/lib/postgresql"
                and CID.fullmatch(mounts[0]["Name"]), "unexpected restore volume")
        volume = mounts[0]["Name"]
        deadline = time.monotonic() + 120
        # The temporary init server is socket-only. Wait until the final server
        # accepts loopback TCP before touching its new database.
        while time.monotonic() < deadline:
            ready = subprocess.run(docker + ["exec", container, "pg_isready", "-h", "127.0.0.1", "-d", DB],
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=5)
            if ready.returncode == 0:
                break
            time.sleep(1)
        else:
            raise ValueError("isolated PostgreSQL did not start")
        sql = docker + ["exec", "-u", "postgres", container, "psql", "-XAt", "-v", "ON_ERROR_STOP=1", "-d", DB]
        require(invoke(sql + ["-c", "SELECT to_regnamespace('platform') IS NULL"]).strip() == b"t",
                "restore database is not empty")
        invoke(sql + ["-c", "CREATE ROLE aba_migrator; CREATE ROLE aba_app;"])
        with dump.open("rb") as source:
            invoke(docker + ["exec", "-i", "-u", "postgres", container, "pg_restore",
                             "--exit-on-error", "--single-transaction", "-d", DB], source=source, timeout=900)
        require(check_db(docker, container) == expected, "restored schema or FORCE RLS differs from source")
        print("PASS isolated PostgreSQL restore, schema 57 and FORCE RLS match source", flush=True)
    finally:
        invoke(docker + ["stop", "--time", "10", container], timeout=30)
        rows = docker + ["ps", "-aq", "--no-trunc", "--filter", "id=" + container]
        for _ in range(30):
            if not invoke(rows).strip():
                break
            time.sleep(0.5)
        else:
            raise ValueError("isolated restore container did not disappear")
        if volume is not None:
            volumes = docker + ["volume", "ls", "-q", "--filter", "name=^" + volume + "$"]
            if invoke(volumes).strip():
                # Remove only the anonymous volume observed on this isolated
                # container. Non-forced removal refuses any concurrent user.
                invoke(docker + ["volume", "rm", volume])
            require(not invoke(volumes).strip(), "isolated restore volume cleanup not verified")
    print("PASS isolated container and anonymous restore volume removed", flush=True)

def restore(args):
    require(sys.platform == "darwin" and os.geteuid() != 0, "restore only as the owner on macOS")
    require(Path(args.openssl).is_absolute(), "provide an absolute path to OpenSSL 3")
    require(invoke([args.openssl, "version"]).startswith(b"OpenSSL 3."),
            "OpenSSL 3 is required for this CMS format; macOS LibreSSL is not supported")
    regular(args.key, private=True)
    record = check_bundle(args.bundle, args.metadata_sha)
    print("PASS metadata, recipient pin and ciphertext SHA-256", flush=True)
    docker = mac_docker()
    with tempfile.TemporaryDirectory(prefix="aba032-offhost-") as work:
        dump = Path(work) / "archive.dump"
        invoke([args.openssl, "cms", "-decrypt", "-binary", "-inform", "DER", "-in", str(args.bundle / "archive.cms"),
                "-recip", str(args.bundle / "recipient.pem"), "-inkey", str(args.key), "-out", str(dump)],
               timeout=900)
        regular(dump, private=True)
        require(digest(dump) == record["source_sha256"], "decrypted source SHA-256 mismatch")
        print("PASS authenticated CMS decryption and source SHA-256", flush=True)
        restore_database(docker, dump, record["database_checks"])


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest="action", required=True)
    modes.add_parser("seal")
    offhost = modes.add_parser("restore")
    offhost.add_argument("--bundle", type=Path, required=True)
    offhost.add_argument("--metadata-sha", required=True)
    offhost.add_argument("--key", type=Path, required=True)
    offhost.add_argument("--openssl", required=True)
    args = parser.parse_args()
    if args.action == "seal":
        seal()
    else:
        restore(args)


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as err:
        # Avoid dumping connection environment, command arguments, or archive data.
        message = str(err) if type(err) is ValueError else type(err).__name__
        print("BLOCKED:", message, file=sys.stderr)
        sys.exit(1)
