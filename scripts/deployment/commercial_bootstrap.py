#!/usr/bin/env python3
"""Root VNC entrypoint. The operator verifies the SHA-256 of this file before use."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import tarfile

BASE = Path("/srv/aba-commercial")
INBOX = Path("/home/aba-admin/aba032")
BUNDLE_SHA256 = "UNPACKAGED"
RECIPIENT = Path("/home/aba-admin/aba031-7c2fe7c/recipient.pem")
FILES = {"manifest.json", "images.tar", "scripts/deployment/commercial_install.py",
         "scripts/deployment/commercial_profile.py", "scripts/deployment/common.py",
         "scripts/deployment/deploy.py", "infrastructure/deployment/compose.production.yml",
         "infrastructure/deployment/pg_hba.production.conf", "infrastructure/deployment/init-roles.sql",
         "infrastructure/deployment/nginx.conf"}


# These hashed files contain configuration only. Docker binds each file
# read-only, and the PostgreSQL and Nginx processes use different runtime UIDs.
RUNTIME_CONFIGS = {"infrastructure/deployment/init-roles.sql",
                   "infrastructure/deployment/pg_hba.production.conf",
                   "infrastructure/deployment/nginx.conf"}


def copy(source, destination, maximum):
    with os.fdopen(os.open(source, os.O_RDONLY | os.O_NOFOLLOW), "rb") as stream:
        info = os.fstat(stream.fileno())
        if not stat.S_ISREG(info.st_mode) or not 0 < info.st_size <= maximum:
            raise ValueError("invalid input")
        with destination.open("xb") as target:
            shutil.copyfileobj(stream, target, 1024 * 1024)


def main():
    if os.geteuid() != 0 or len(sys.argv) != 1 or len(BUNDLE_SHA256) != 64:
        raise ValueError("verified root bootstrap required")
    os.umask(0o077)
    os.environ.clear()
    os.environ.update(PATH="/usr/sbin:/usr/bin:/sbin:/bin", LANG="C.UTF-8", DOCKER_HOST="unix:///var/run/docker.sock")
    BASE.mkdir(mode=0o700)
    copy(Path(__file__), BASE / "launch.py", 65536)
    copy(RECIPIENT, BASE / "recipient.pem", 65536)
    archive = BASE / "release.tar"
    copy(INBOX / "release.tar", archive, 2 * 1024**3)
    with archive.open("rb") as data:
        if hashlib.file_digest(data, "sha256").hexdigest() != BUNDLE_SHA256:
            raise ValueError("archive checksum")
    root = BASE / "release"
    root.mkdir(mode=0o700)
    with tarfile.open(archive, "r:") as bundle:
        members = bundle.getmembers()
        if len(members) != len(FILES) or {m.name for m in members} != FILES or not all(m.isfile() for m in members):
            raise ValueError("unexpected archive files")
        for member in members:
            path = root / member.name
            path.parent.mkdir(parents=True, exist_ok=True)
            with bundle.extractfile(member) as stream, path.open("xb") as target:
                shutil.copyfileobj(stream, target)
            if member.name in RUNTIME_CONFIGS:
                path.chmod(0o444)
    manifest = json.loads((root / "manifest.json").read_bytes())
    for name in FILES - {"manifest.json", "images.tar"}:
        if hashlib.sha256((root / name).read_bytes()).hexdigest() != manifest["files"][name]:
            raise ValueError("manifest checksum")
    command = ["docker", "image", "load", "--input", str(root / "images.tar")]
    subprocess.run(command, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=160)
    os.execv("/usr/bin/python3", ["python3", "-IB", str(BASE / "launch.py"), "install"])


if __name__ == "__main__":
    if Path(__file__).resolve() == BASE / "launch.py":
        sys.path.insert(0, str(BASE / "release/scripts/deployment"))
        from commercial_install import main as run
        try:
            run()
        except Exception as error:
            print("BLOCKED", type(error).__name__, str(error) if isinstance(error, ValueError) and len(str(error)) < 90 else "")
            sys.exit(1)
    else:
        main()
