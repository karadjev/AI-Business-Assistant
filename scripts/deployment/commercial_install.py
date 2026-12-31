#!/usr/bin/env python3
"""Install the closed ABA-032 project. Only a verified, root-owned bundle may run."""
import fcntl
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import time

from commercial_profile import PROFILE, PROJECT, ROOT, validate
from deploy import check_secrets, invoke, private_directory, private_file

BASE = Path("/srv/aba-commercial")
CREDENTIALS = BASE / "secrets"
ENV = BASE / "profile.env"
BACKUPS = BASE / "backups"
HOST = "app.ai-business-store.com"
NETWORK = ipaddress.ip_network("172.30.248.0/28")
ADDRESS = str(NETWORK[10])
CERT_HASH = "5f74eb459dfbe4870ce744b2a12165f9f6729c63f8105a62430794515eb6d452"
ROLE = "aba_commercial"
UNIT = "aba-commercial-backup"
COMPOSE = ["docker", "compose", "-p", PROJECT, "--env-file", str(ENV), "-f", str(PROFILE)]


def require(condition, label):
    if not condition:
        raise ValueError(label)


def write(path, content, uid=0):
    with path.open("xb") as target:
        target.write(content)
        os.fchown(target.fileno(), uid, uid)
        os.fchmod(target.fileno(), 0o400)
        os.fsync(target.fileno())


def credentials():
    CREDENTIALS.mkdir(mode=0o700)
    for role in ("admin", "app", "migrator"):
        password = secrets.token_hex(24)
        write(CREDENTIALS / (role + "_password"), password.encode(), 70)
        if role != "admin":
            name = "database_url" if role == "app" else "migration_database_url"
            dsn = f"postgresql://aba_{role}:{password}@postgres/{ROLE}?sslmode=verify-full&sslrootcert=/run/secrets/db_ca"
            write(CREDENTIALS / name, dsn.encode(), 10001)
    for name in ("auth_email_key", "retention_key"):
        write(CREDENTIALS / name, secrets.token_hex(32).encode(), 10001)
    for role, uid, host in (("db", 70, "postgres"), ("proxy", 101, HOST)):
        cert, key = CREDENTIALS / (role + "_certificate"), CREDENTIALS / (role + "_key")
        invoke(["openssl", "req", "-new", "-x509", "-nodes", "-newkey", "rsa:3072", "-days", "365",
                "-subj", "/CN=" + host, "-addext", "subjectAltName=DNS:" + host,
                "-keyout", str(key), "-out", str(cert)])
        os.chown(key, uid, uid)
        key.chmod(0o400)
        cert.chmod(0o444)
    shutil.copyfile(CREDENTIALS / "db_certificate", CREDENTIALS / "db_ca")
    (CREDENTIALS / "db_ca").chmod(0o444)


def check_host():
    require(os.geteuid() == 0 and os.uname().machine == "x86_64", "root linux/amd64 required")
    require(Path("/sys/fs/cgroup/cgroup.controllers").is_file(), "cgroup v2")
    require(os.cpu_count() >= 4 and shutil.disk_usage(BASE).free >= 12 * 2**30, "VPS size")
    mem = Path("/proc/meminfo").read_text().split("MemAvailable:")[1].split()[0]
    require(int(mem) >= 4 * 1024**2, "insufficient available RAM")
    require(not invoke(["docker", "ps", "-aq", "--filter", "label=com.docker.compose.project=" + PROJECT]), "project exists")
    require(not invoke(["docker", "volume", "ls", "-q", "--filter", "name=^aba-commercial_database$"]), "database exists")
    networks = json.loads(invoke(["docker", "network", "inspect", *invoke(["docker", "network", "ls", "-q"]).split()]))
    occupied = [row["Subnet"] for n in networks for row in n["IPAM"].get("Config") or [] if row.get("Subnet")]
    occupied.extend(row["dst"] for row in json.loads(invoke(["ip", "-j", "route"])) if row.get("dst") not in (None, "default"))
    require(not any(NETWORK.overlaps(ipaddress.ip_network(net, strict=False)) for net in occupied), "subnet collision")
    require(not any((Path("/etc/systemd/system") / (UNIT + "." + kind)).exists() for kind in ("timer", "service")), "backup unit exists")


def recipient():
    cert = BASE / "recipient.pem"
    require(hashlib.sha256(private_file(cert)).hexdigest() == CERT_HASH, "backup public certificate")
    invoke(["openssl", "x509", "-in", str(cert), "-checkend", "86400", "-noout"])
    return cert


def config():
    cfg = json.loads(invoke(COMPOSE + ["config", "--format", "json"]))
    validate(cfg)
    check_secrets(cfg, False, commercial=True)
    require(all(Path(s["file"]) == CREDENTIALS / k for k, s in cfg["secrets"].items()), "secret paths")
    return cfg


def database():
    service = json.loads(invoke(COMPOSE + ["ps", "--format", "json", "postgres"]))
    require(service["Project"] == PROJECT and service["Health"] == "healthy", "postgres service")
    row = json.loads(invoke(["docker", "inspect", service["ID"]]))[0]
    require(any(m.get("Name") == PROJECT + "_database" and m["Destination"] == "/var/lib/postgresql"
                for m in row["Mounts"]), "database binding")
    return service["ID"]


def export_for_owner(path, name):
    # Only public TLS material and ciphertext are handed to the SSH operator.
    # Files in the untrusted inbox must be written with that user's rights.
    with path.open("rb") as source:
        subprocess.run(["runuser", "-u", "aba-admin", "--", "/bin/sh", "-ec",
                        'umask 077; set -C; cat > "$1"', "sh", "/home/aba-admin/aba032/" + name],
                       stdin=source, check=True, timeout=30)


def backup(restore=None):
    cert = recipient()
    private_directory(BACKUPS)
    target = BACKUPS / (time.strftime("%Y%m%dT%H%M%SZ", time.gmtime()) + "-" + secrets.token_hex(5) + ".cms")
    command = ["docker", "exec", "-u", "postgres", database(), "pg_dump", "-Fc", "-d", ROLE]
    with target.open("xb") as sink, subprocess.Popen(command, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL) as dump:
        with dump.stdout:
            seal = ["openssl", "cms", "-encrypt", "-binary", "-aes-256-gcm", "-outform", "DER", str(cert)]
            if restore is None:
                code = subprocess.run(seal, stdin=dump.stdout, stdout=sink, stderr=subprocess.DEVNULL, timeout=300).returncode
            else:
                # The initial empty database is restored from the same streamed bytes.
                # Only the owner's off-host key can authenticate the final ciphertext.
                digest = hashlib.sha256()
                with subprocess.Popen(seal, stdin=subprocess.PIPE, stdout=sink, stderr=subprocess.DEVNULL) as encrypt, \
                        subprocess.Popen(["docker", "exec", "-i", "-u", "postgres", restore, "pg_restore",
                                          "--exit-on-error", "--single-transaction", "-d", ROLE],
                                         stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) as check:
                    for chunk in iter(lambda: dump.stdout.read(1024 * 1024), b""):
                        digest.update(chunk)
                        encrypt.stdin.write(chunk)
                        check.stdin.write(chunk)
                    encrypt.stdin.close()
                    check.stdin.close()
                    require(check.wait(timeout=90) == 0, "restore")
                    code = encrypt.wait(timeout=90)
                print("SOURCE SHA256", digest.hexdigest(), flush=True)
        require(dump.wait(timeout=30) == 0 and code == 0, "encrypted backup")
        os.fsync(sink.fileno())
    require(target.stat().st_size > 1024, "incomplete archive")
    invoke(["openssl", "cms", "-cmsout", "-inform", "DER", "-in", str(target), "-out", "/dev/null"])
    with target.open("rb") as stream:
        checksum = hashlib.file_digest(stream, "sha256").hexdigest()
    write(target.with_suffix(".sha256"), (checksum + "  " + target.name + "\n").encode())
    print("SEALED", target.name, checksum, flush=True)
    if restore is not None:
        export_for_owner(target, "initial.cms")


def initial_restore(image):
    command = ["docker", "run", "--rm", "-d", "--network", "none", "--pull", "never",
               "--memory", "512m", "--memory-swap", "512m", "--cpus", "0.5",
               "--security-opt", "no-new-privileges:true", "--tmpfs", "/var/lib/postgresql:rw,nosuid,nodev,size=256m",
               "-e", "POSTGRES_DB=" + ROLE, "-e", "POSTGRES_PASSWORD_FILE=/run/secrets/admin_password",
               "-v", str(CREDENTIALS / "admin_password") + ":/run/secrets/admin_password:ro"]
    instance = invoke(command + [image]).strip()
    require(len(instance) == 64, "restore instance")
    try:
        for _ in range(60):
            if "PostgreSQL init process complete" in invoke(["docker", "logs", instance]):
                break
            time.sleep(1)
        else:
            raise ValueError("restore startup")
        invoke(["docker", "exec", "-u", "postgres", instance, "psql", "-X", "-v", "ON_ERROR_STOP=1",
                "-d", ROLE, "-c", "CREATE ROLE aba_migrator; CREATE ROLE aba_app;"])
        backup(instance)
        query = "SELECT max(version_id) FROM platform.goose_db_version WHERE is_applied"
        result = invoke(["docker", "exec", "-u", "postgres", instance, "psql", "-XAt", "-d", ROLE, "-c", query])
        require(result.strip() == "57", "restored schema")
        print("PASS isolated stream restore 57", flush=True)
    finally:
        invoke(["docker", "stop", instance])


def schedule():
    folder = Path("/etc/systemd/system")
    service = f"""[Unit]
Description=ABA-032 encrypted commercial backup
After=docker.service
Requires=docker.service
[Service]
Type=oneshot
User=root
UMask=0077
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths={BACKUPS} {BASE}
MemoryMax=512M
MemorySwapMax=0
TimeoutStartSec=360
ExecStart=/usr/bin/python3 -IB {BASE}/launch.py backup
"""
    timer = """[Unit]
Description=ABA-032 commercial database backup schedule
[Timer]
OnCalendar=*-*-* 03:15:00 UTC
Persistent=true
[Install]
WantedBy=timers.target
"""
    for kind, content in (("service", service), ("timer", timer)):
        write(folder / (UNIT + "." + kind), content.encode())
    invoke(["systemctl", "daemon-reload"])
    invoke(["systemctl", "enable", "--now", UNIT + ".timer"])
    require(invoke(["systemctl", "is-active", UNIT + ".timer"]).strip() == "active", "schedule")


def acceptance():
    for name in ("postgres", "api", "worker", "web", "proxy"):
        row = json.loads(invoke(COMPOSE + ["ps", "--format", "json", name]))
        require(row["State"] == "running" and row["Health"] in ("healthy", ""), name)
        print("SERVICE", name, row["State"], row["Health"], flush=True)
    db = database()
    version = invoke(["docker", "exec", "-u", "postgres", db, "psql", "-XAt", "-d", ROLE, "-c",
                      "SELECT max(version_id) FROM platform.goose_db_version WHERE is_applied"]).strip()
    require(version == "57", "schema")
    cert = CREDENTIALS / "proxy_certificate"
    for path in ("/", "/login", "/pricing", "/api/v1/auth/registration-options"):
        result = invoke(["curl", "--noproxy", "*", "--silent", "--show-error", "--fail", "--max-time", "12",
                         "--cacert", str(cert), "--resolve", f"{HOST}:8443:{ADDRESS}", f"https://{HOST}:8443" + path])
        require(result, "HTTPS " + path)
        if path.endswith("registration-options"):
            state = json.loads(result)
            require(not state["email_code_enabled"] and not state["legal"]["version"], "registration closed")
    print("PRIVATE HTTPS", HOST, ADDRESS, "schema", version, flush=True)
    print("TLS SHA256", hashlib.sha256(cert.read_bytes()).hexdigest(), flush=True)


def install():
    check_host()
    recipient()
    private_directory(BASE)
    manifest = json.loads(private_file(ROOT / "manifest.json", 1024**2))
    require(manifest["database_schema"] == 57, "schema")
    images = manifest["images"]
    for role in ("postgres", "proxy"):
        require(invoke(["docker", "image", "inspect", "--format", "{{.Id}}", images[role]]).strip() == images[role], role)
    for role in ("api", "web"):
        require(invoke(["docker", "image", "inspect", "--format", "{{.Id}}", images[role]]).strip() == images[role], role)
    BACKUPS.mkdir(mode=0o700)
    credentials()
    settings = {"ABA_COMMERCIAL_ORIGIN": "https://" + HOST, "ABA_COMMERCIAL_SECRETS_DIR": str(CREDENTIALS),
                "ABA_COMMERCIAL_SUBNET": str(NETWORK), "ABA_COMMERCIAL_PROXY_ADDRESS": ADDRESS,
                "ABA_COMMERCIAL_API_IMAGE": images["api"], "ABA_COMMERCIAL_WEB_IMAGE": images["web"],
                "ABA_POSTGRES_IMAGE": images["postgres"], "ABA_PROXY_IMAGE": images["proxy"]}
    write(ENV, "".join(f"{key}={value}\n" for key, value in settings.items()).encode())
    config()
    print("PASS isolated configuration", flush=True)
    invoke(COMPOSE + ["up", "-d", "--pull", "never", "--wait", "--wait-timeout", "150"], timeout=190)
    acceptance()
    export_for_owner(CREDENTIALS / "proxy_certificate", "proxy_certificate.pem")
    initial_restore(images["postgres"])
    schedule()
    print("PASS private stack and timer; owner recovery verification pending", flush=True)


def main():
    os.umask(0o077)
    require(os.geteuid() == 0 and ROOT == BASE / "release", "private install path")
    with (BASE / "lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if sys.argv[1:] == ["install"]:
            install()
        elif sys.argv[1:] == ["backup"]:
            backup()
        elif sys.argv[1:] == ["status"]:
            acceptance()
        else:
            raise ValueError("invalid operation")


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        print("BLOCKED", type(error).__name__, str(error) if isinstance(error, ValueError) and len(str(error)) < 90 else "", flush=True)
        sys.exit(1)
