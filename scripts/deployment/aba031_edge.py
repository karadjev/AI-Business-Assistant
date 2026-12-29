#!/usr/bin/env python3
"""Read-only VNC preflight. The candidate is never loaded into the running Nginx."""
import hashlib
import os
from pathlib import Path
import re
import subprocess
import sys

PUBLIC = ("/legal/terms", "/legal/offer", "/legal/requisites")
SITE = Path("/etc/nginx/sites-available/aba-staging")
REALM = 'auth_basic "AI Business Assistant staging";'


def candidate(source):
    # Reuse the already reviewed, host-scoped pricing location verbatim.
    match = re.search(r"(?m)^( +)location = /pricing \{\n(.*?)^\1\}", source, re.S)
    if not match or source.count("location = /pricing {") != 1:
        raise ValueError("Expected one exact pricing location")
    block = match.group()
    if any(re.search(r"location\s+[^\n{]*" + path + r"\b", source) for path in PUBLIC):
        raise ValueError("Existing legal location requires review")
    if not all(token in block for token in (
        "auth_basic $aba022_public_realm;", "limit_except GET { deny all; }",
        "proxy_ssl_verify on;", "proxy_ssl_trusted_certificate ", "proxy_set_header Authorization \"\";",
    )):
        raise ValueError("Pricing protection or upstream verification changed")
    if not re.search(r'map \$host \$aba022_public_realm\s*\{\s*default "AI Business Assistant staging";\s*ai-business-store\.com off;\s*\}', source):
        raise ValueError("Public host map changed")
    if REALM not in source or "location / {" not in source:
        raise ValueError("Protected fallback not found")
    extra = "\n\n".join(block.replace("location = /pricing {", "location = " + path + " {") for path in PUBLIC)
    return source[:match.end()] + "\n\n" + extra + source[match.end():]


def run(*args):
    return subprocess.run(args, text=True, capture_output=True, timeout=30, check=True).stdout


def inspect():
    if os.geteuid() != 0:
        raise ValueError("Use root VNC")
    os.environ["PATH"] = "/usr/sbin:/usr/bin:/sbin:/bin"
    os.environ["DOCKER_HOST"] = "unix:///var/run/docker.sock"
    os.environ.pop("DOCKER_CONTEXT", None)
    print(run("systemctl", "show", "ssh", "nginx", "docker", "aba-local-llm", "aba-brevo-tunnel",
              "aba-backup.timer", "aba-staging-monitor.timer", "-p", "Id", "-p", "ActiveState").strip())
    print(run("df", "-h", "/").strip())
    print(run("docker", "ps", "--format", "{{.Names}} {{.Status}}").strip())
    journal = run("journalctl", "-u", "ssh", "--since", "2026-12-25 16:00:00 UTC",
                  "--until", "2026-12-25 22:00:00 UTC", "--no-pager", "-q", "-o", "cat")
    print("SSH window lines", len(journal.splitlines()), "throttle/timeout events",
          len(re.findall(r"MaxStartups|throttling|drop connection|timeout", journal, re.I)))
    loaded = run("nginx", "-T")
    enabled = Path("/etc/nginx/sites-enabled/aba-staging")
    if enabled.resolve(strict=True) != SITE or not any(
        "# configuration file " + str(path) + ":" in loaded for path in (enabled, SITE)
    ):
        raise ValueError("Unexpected active Nginx site")
    source = SITE.read_text()
    if source.strip() not in loaded:
        raise ValueError("Nginx dump differs from disk")
    preview = candidate(source)
    print("Legal routes inherit staging Basic Auth. Pricing uses the public host map.")
    print("Original SHA-256", hashlib.sha256(source.encode()).hexdigest())
    print("Proposed SHA-256", hashlib.sha256(preview.encode()).hexdigest())
    print("No changes applied.")


if __name__ == "__main__":
    try:
        inspect()
    except (ValueError, OSError, subprocess.SubprocessError) as error:
        sys.exit("BLOCKED " + (str(error) if isinstance(error, ValueError) else type(error).__name__))
