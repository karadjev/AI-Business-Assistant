#!/usr/bin/env python3
"""Build a rehearsal-only candidate from checked binaries and cached support images."""
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import pwd
import secrets
import shutil
import subprocess
import sys
import tempfile

sys.dont_write_bytecode = True
from deploy import invoke
from importlib.machinery import SourceFileLoader

HERE = Path(__file__).resolve().parent
rehearsal = SourceFileLoader("play2go_rehearsal", str(HERE / "play2go-release-rehearsal.py")).load_module()
protected = rehearsal.protected
require = rehearsal.require


def write_private(path, value, uid=0):
    with path.open("x") as stream:
        stream.write(value + "\n")
    os.chown(path, uid, uid)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def subnet():
    ids = invoke(["docker", "network", "ls", "-q"]).split()
    networks = json.loads(invoke(["docker", "network", "inspect", *ids]))
    occupied = []
    for network in networks:
        ipam = network.get("IPAM") or {}
        for entry in ipam.get("Config") or []:
            if entry is not None and entry.get("Subnet"):
                occupied.append(ipaddress.ip_network(entry["Subnet"]))
    occupied += [ipaddress.ip_network(row["dst"], strict=False)
                 for row in json.loads(invoke(["ip", "-j", "route"])) if row.get("dst") not in (None, "default")]
    for number in range(250, 220, -1):
        block = ipaddress.ip_network(f"172.30.{number}.0/28")
        if not any(other.version == 4 and block.overlaps(other) for other in occupied):
            return block
    raise ValueError("no free internal subnet for rehearsal")


def generate_secrets(directory):
    directory.mkdir(mode=0o700)
    credentials = {role: secrets.token_hex(24) for role in ("admin", "app", "migrator")}
    for role, value in credentials.items():
        write_private(directory / (role + "_password"), value, 70)
    for name in ("auth_email_key", "retention_key", "telegram_key", "whatsapp_key"):
        write_private(directory / name, secrets.token_hex(32), 10001)
    for role, name in (("app", "database_url"), ("migrator", "migration_database_url")):
        dsn = f"postgresql://aba_{role}:{credentials[role]}@postgres/aba_stage?sslmode=verify-full&sslrootcert=/run/secrets/db_ca"
        write_private(directory / name, dsn, 10001)
    for role, uid, domain in (("db", 70, "postgres"), ("proxy", 101, "aba-rehearsal.invalid")):
        key, cert = directory / (role + "_key"), directory / (role + "_certificate")
        invoke(["openssl", "req", "-new", "-x509", "-nodes", "-newkey", "rsa:2048", "-days", "2",
                "-subj", "/CN=" + domain, "-addext", "subjectAltName=DNS:" + domain,
                "-keyout", str(key), "-out", str(cert)])
        os.chown(key, uid, uid)
        key.chmod(0o400)
        cert.chmod(0o444)
    shutil.copyfile(directory / "db_certificate", directory / "db_ca")
    (directory / "db_ca").chmod(0o444)


def unpack_setup(active):
    require(os.geteuid() == 0, "root shell required")
    protected(HERE / "play2go-release-rehearsal.py")
    rehearsal.release_path(active["release"], active["manifest_sha256"])
    guard = protected(rehearsal.ACTIVE_GUARD)
    invoke([sys.executable, str(guard), "check"])
    rehearsal.validate(Path(active["release"]), protected(active["env"], private=True), active["project"],
                       protected(active["override"]), active["volume"])
    manifest = json.loads((Path(active["release"]) / "manifest.json").read_text())
    tag = "aba-010-rehearsal-api"
    package = HERE.parents[1]
    build = Path(tempfile.mkdtemp(prefix="aba-010-build-", dir="/var/tmp"))
    try:
        for part in ("api", "worker", "migrate", "healthcheck", "runtime-entrypoint"):
            shutil.copyfile(protected(package / "bin" / part), build / part)
            (build / part).chmod(0o755)
        shutil.copyfile("/etc/ssl/certs/ca-certificates.crt", build / "ca-certificates.crt")
        shutil.copyfile(protected(package / "infrastructure/deployment/api.Dockerfile"), build / "Dockerfile")
        invoke(["docker", "build", "--platform", "linux/amd64", "--network", "none", "--pull=false",
                "-t", tag, str(build)], timeout=120)
    finally:
        shutil.rmtree(build)
    images = dict(manifest["images"], api=invoke(["docker", "image", "inspect", "--format", "{{.Id}}", tag]).strip())
    candidate = Path(tempfile.mkdtemp(prefix="aba-010-candidate-", dir="/var/lib"))
    print(f"Rehearsal candidate {candidate}", flush=True)
    shutil.copytree(package / "infrastructure", candidate / "infrastructure")
    files = {str(f.relative_to(candidate)): digest(f) for f in (candidate / "infrastructure").rglob("*") if f.is_file()}
    candidate_manifest = candidate / "manifest.json"
    candidate_manifest.write_text(json.dumps({
        "schema": 1, "release": "aba-010-rehearsal", "platform": "linux/amd64",
        "database_schema": int((package / "database-schema").read_text()), "images": images,
        "runtime_security_admission_version": 2, "files": files, "status": "REHEARSAL_ONLY",
    }))
    generate_secrets(candidate / "secrets")
    network = subnet()
    environment = candidate / "environment"
    flags = [f"ABA_{key.upper()}_IMAGE={value}" for key, value in images.items()]
    flags += [f"ABA_SECRETS_DIR={candidate / 'secrets'}", f"ABA_PRIVATE_SUBNET={network}",
              f"ABA_PROXY_ADDRESS={network[10]}", "ABA_PUBLIC_ORIGIN=https://aba-rehearsal.invalid:8443",
              "ABA_DISABLE_EMAIL_ACTIONS=true"]
    write_private(environment, "\n".join(flags))

    try:
        account = pwd.getpwnam("aba-llm")
    except KeyError:
        invoke(["useradd", "--system", "--user-group", "--no-create-home", "--shell", "/usr/sbin/nologin", "aba-llm"])
        account = pwd.getpwnam("aba-llm")
    require(account.pw_uid != 0 and account.pw_shell == "/usr/sbin/nologin", "dedicated model identity required")
    launch_dir = Path("/etc/aba-local-llm")
    launch_dir.mkdir(mode=0o755, exist_ok=True)
    runtime = launch_dir / "runtime.path"
    source = protected(Path("/opt/avero-llm-qwen3-1.7b/runtime.path"))
    if not runtime.exists():
        with runtime.open("xb") as file:
            file.write(source.read_bytes())
        runtime.chmod(0o644)
    require(protected(runtime).read_bytes() == source.read_bytes(), "existing model launcher points to a different runtime")
    return candidate, {
        "active": active, "candidate_release": str(candidate), "candidate_manifest_sha256": digest(candidate_manifest),
        "candidate_env": str(environment), "unit": str(package / "aba-local-llm.service"),
        "synthetic_smoke": str(HERE / "play2go-llm-probe.sh"), "synthetic_user": "aba-llm",
    }


if __name__ == "__main__":
    os.umask(0o077)
    require(len(sys.argv) <= 2, "provide at most one active record path")
    active = json.loads(protected(sys.argv[1] if len(sys.argv) == 2 else "/root/aba-active.json", private=True).read_text())
    candidate, config = unpack_setup(active)
    config_path = candidate / "rehearsal.json"
    write_private(config_path, json.dumps(config, indent=2))
    print(f"Operator configuration {config_path}", flush=True)
    os.execv(sys.executable, [sys.executable, str(HERE / "play2go-release-rehearsal.py"), str(config_path)])
