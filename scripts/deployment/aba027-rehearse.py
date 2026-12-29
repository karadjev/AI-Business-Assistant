#!/usr/bin/env python3
"""Rehearse ABA-027 using a production read-only snapshot and disposable private stacks."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import tempfile
from importlib.machinery import SourceFileLoader

sys.dont_write_bytecode = True
from deploy import invoke
from backup import digest
import rehearsal_scope

HERE = Path(__file__).resolve().parent
prepare = SourceFileLoader("aba027_prepare", str(HERE / "play2go-prepare-rehearsal.py")).load_module()
rehearsal = prepare.rehearsal
require = rehearsal.require
protected = rehearsal.protected
PRODUCTS = {"CUSTOMER_SUPPORT", "SALES", "INVENTORY", "MARKETING", "FINANCE", "ANALYTICS", "BUSINESS_MANAGER"}


def catalog(base):
    js = """
Promise.all([
  fetch('http://api:8080/api/v1/subscription-plans').then(async r => {
    if (!r.ok) throw Error('catalog');
    return r.json();
  }),
  fetch('http://127.0.0.1:3000/pricing').then(async r => {
    const html = await r.text();
    return r.ok && html.includes('Онлайн-оплата пока недоступна') &&
      html.includes('Полный бизнес') && html.includes('Индивидуальная') &&
      /2\\s990/.test(html) && /18\\s000/.test(html);
  }),
  ...['terms','offer','requisites'].map(async kind => {
    const response = await fetch('http://127.0.0.1:3000/legal/'+kind, {redirect:'error'});
    const html = await response.text();
    return response.ok && (kind === 'requisites' ? html.includes('Реквизиты продавца пока не опубликованы') :
      html.includes('Черновик для юридической проверки'));
  }),
]).then(result => console.log(JSON.stringify(result))).catch(() => process.exit(1));
"""
    marketplace, pricing, *legal = json.loads(invoke(base + ["exec", "-T", "web", "/usr/bin/node", "-e", js]))
    require(pricing and all(legal) and marketplace["currency"] == "RUB"
            and marketplace["full_business"] == {"code": "FULL_BUSINESS", "monthly_price_kopecks": 1800000}
            and len(marketplace["products"]) == len(PRODUCTS)
            and {p["code"] for p in marketplace["products"]} == PRODUCTS
            and all(p["monthly_price_kopecks"] == 299000 for p in marketplace["products"]),
            "anonymous pricing or catalog mismatch")


def fingerprints(base):
    result = {}
    ordered = {table: "id" for table in ("users", "organizations", "products", "product_variants", "orders", "messages")}
    ordered["inventory"] = "organization_id, variant_id"
    for table, key in ordered.items():
        row = "to_jsonb(t)"
        if table == "users":
            row += " - ARRAY['accepted_legal_version','accepted_legal_at','onboarding_draft','onboarding_revision']"
        cmd = base + ["exec", "-T", "postgres", "psql", "-XqAt", "-U", "postgres", "-d", "aba_stage",
                      "-v", "ON_ERROR_STOP=1", "-c",
                      f"COPY (SELECT ({row})::text FROM platform.{table} t ORDER BY {key}) TO STDOUT"]
        with tempfile.TemporaryFile() as rows:
            subprocess.run(cmd, stdin=subprocess.DEVNULL, stdout=rows, stderr=subprocess.DEVNULL,
                           timeout=180, check=True)
            rows.seek(0)
            result[table] = hashlib.file_digest(rows, "sha256").hexdigest()
    return result


def check_schema(snapshot, schema):
    require(snapshot["schema"] == snapshot["goose"] == schema and snapshot["restricted"]
            and snapshot["forced"] > 0 and snapshot["unforced"] == 0, "schema or FORCE RLS mismatch")


def clone_env(path, manifest, secret_dir):
    block = prepare.subnet()
    values = {f"ABA_{role.upper()}_IMAGE": image for role, image in manifest["images"].items()}
    values.update(ABA_RELEASE=manifest["release"], ABA_SECRETS_DIR=str(secret_dir),
                  ABA_PRIVATE_SUBNET=str(block), ABA_PROXY_ADDRESS=str(block[10]),
                  ABA_PUBLIC_ORIGIN="https://aba-rehearsal.invalid")
    path.write_text("".join(f"{key}={value}\n" for key, value in values.items()))


def start_clone(base, manifest):
    invoke(base + ["up", "-d", "--wait", "--wait-timeout", "120", "mailpit", "api", "worker", "web"],
           timeout=150)
    rehearsal.wait_ready(base)
    for role in ("api", "worker", "web"):
        container = invoke(base + ["ps", "-q", role]).strip()
        state, image = json.loads(invoke(["docker", "inspect", "--format", "[{{json .State}},{{json .Image}}]", container]))
        expected = manifest["images"]["api" if role == "worker" else role]
        require(state["Health"]["Status"] == "healthy" and image == expected,
                f"isolated {role} is not healthy or image differs from manifest")


def run(manifest_sha, image_sha, target_schema=49):
    require(os.geteuid() == 0, "root VNC shell required")
    for key in list(os.environ):
        if key.startswith(("ABA_", "DOCKER_", "COMPOSE_", "PG")):
            del os.environ[key]
    os.environ["DOCKER_HOST"] = "unix:///var/run/docker.sock"
    os.environ["PATH"] = "/usr/sbin:/usr/bin:/sbin:/bin"
    os.umask(0o077)

    candidate = rehearsal.release_path(HERE.parents[1], manifest_sha)
    target = json.loads((candidate / "manifest.json").read_bytes())
    require(target["database_schema"] == target_schema and target["status"] == "PACKAGE_ONLY_NOT_DEPLOYMENT_GO",
            "manifest does not match the requested rehearsal schema")
    for name, expected in target["files"].items():
        file = protected(candidate / name)
        require(file.is_relative_to(candidate) and digest(file) == expected, "package file checksum mismatch")
    archive = protected(candidate / "images.tar")
    require(digest(archive) == image_sha, "image archive checksum mismatch")
    guard = protected(rehearsal.ACTIVE_GUARD)
    active = SourceFileLoader("aba027_active_release", str(guard)).load_module()
    record, active_base, previous, original = active.load()
    active.check_live(record, original)
    active_config = hashlib.sha256(invoke(active_base + ["config", "--format", "json"]).encode()).hexdigest()
    source_schema = record["database_schema"]
    require(source_schema == 46, f"active schema {source_schema}; rehearsal plan requires reviewed schema 46")
    active_snapshot = rehearsal.snapshot(active_base)
    check_schema(active_snapshot, source_schema)
    existing, tags = rehearsal_scope.reserve(active.PROJECT, record["postgres_active_volume"])
    print(f"Active schema/Goose {source_schema}; active manifest {record['manifest_sha256']}; "
          f"volume {record['postgres_active_volume']}; six healthy services", flush=True)

    evidence = Path(tempfile.mkdtemp(prefix="aba027-rehearsal-", dir="/var/backups"))
    print(f"Private backup and evidence: {evidence}", flush=True)
    backup = evidence / "active.dump"
    invoke(rehearsal.backup_args(previous, Path(active_base[3]), active.PROJECT, backup) +
           ["backup", "--compose-override", active_base[7], "--expected-volume", record["postgres_active_volume"]],
           timeout=900)
    backup_sha256 = digest(backup)
    require(backup_sha256 == backup.with_suffix(".dump.sha256").read_text().strip(), "backup checksum mismatch")
    print(f"Backup SHA-256 {backup_sha256}", flush=True)

    invoke(["docker", "image", "load", "-i", str(archive)], timeout=600)
    projects = []
    try:
        with tempfile.TemporaryDirectory(prefix="aba027-config-", dir="/var/lib") as temp:
            secret_dir = Path(temp) / "secrets"
            prepare.generate_secrets(secret_dir)
            try:
                env = Path(temp) / "candidate.env"
                clone_env(env, target, secret_dir)
                rehearsal_scope.require_free(rehearsal_scope.inventory(), rehearsal_scope.PREFIX + tags[0])
                clone, _ = rehearsal.restore(candidate, env, backup, tags[0], projects)
                rehearsal_scope.verify_scope(existing, clone[-1], rehearsal_scope.inventory())
                restored = rehearsal.snapshot(clone)
                check_schema(restored, source_schema)
                original_data = fingerprints(clone)
                invoke(clone + ["run", "--rm", "--no-deps", "-T", "migrate"], timeout=180)
                migrated = rehearsal.snapshot(clone)
                check_schema(migrated, target_schema)
                require(migrated["forced"] == restored["forced"] + 1 and fingerprints(clone) == original_data,
                        "migration altered protected data or FORCE RLS inventory")
                rehearsal.rls(clone)
                start_clone(clone, target)
                catalog(clone)
                if target_schema >= 51:
                    from legal_rehearsal import check as check_legal_rehearsal
                    check_legal_rehearsal(sys.modules[__name__], clone)
                rehearsal_scope.cleanup(existing, clone)
                projects.remove(clone)
                print(f"Restored production archive, migrated to {target_schema}, verified protected data, RLS, API, worker and pricing", flush=True)

                env = Path(temp) / "rollback.env"
                clone_env(env, original, secret_dir)
                rehearsal_scope.require_free(rehearsal_scope.inventory(), rehearsal_scope.PREFIX + tags[1])
                rollback, _ = rehearsal.restore(previous, env, backup, tags[1], projects)
                rehearsal_scope.verify_scope(existing, rollback[-1], rehearsal_scope.inventory())
                require(rehearsal.snapshot(rollback) == restored and fingerprints(rollback) == original_data,
                        "rollback restore differs from the original data")
                start_clone(rollback, original)
                rehearsal_scope.cleanup(existing, rollback)
                projects.remove(rollback)
                print("Rollback rehearsal passed with original images and a separate restored schema 46", flush=True)
            finally:
                for project in reversed(projects):
                    rehearsal_scope.cleanup(existing, project)
    finally:
        current, _, _, current_manifest = active.load()
        require(current == record, "active record changed during rehearsal")
        require(hashlib.sha256(invoke(active_base + ["config", "--format", "json"]).encode()).hexdigest()
                == active_config, "active Compose configuration changed during rehearsal")
        active.check_live(current, current_manifest)
        check_schema(rehearsal.snapshot(active_base), source_schema)
        rehearsal_scope.verify_preserved(existing, rehearsal_scope.inventory())
    receipt = {"source_manifest": record["manifest_sha256"], "candidate_manifest": manifest_sha,
               "source_schema": source_schema, "target_schema": target_schema, "backup_sha256": backup_sha256,
               "restore": "pass", "rollback": "pass", "api_worker_pricing": "pass",
               "projects": [rehearsal_scope.PREFIX + tag for tag in tags],
               "preserved_resources": len(existing)}
    path = evidence / "rehearsal.json"
    payload = (json.dumps(receipt, indent=2, allow_nan=False) + "\n").encode()
    require(re.fullmatch(r"[a-f0-9]{64}", receipt["backup_sha256"]), "invalid receipt backup digest")
    with (evidence / "rehearsal.json.tmp").open("xb") as stream:
        stream.write(payload)
        stream.flush()
        os.fsync(stream.fileno())
    (evidence / "rehearsal.json.tmp").rename(path)
    require(json.loads(path.read_bytes()) == receipt, "receipt readback mismatch")
    print(f"PASS rehearsal receipt: {path} SHA-256 {digest(path)}", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("manifest_sha256")
    parser.add_argument("images_sha256")
    parser.add_argument("--target-schema", type=int, choices=(49, 50, 51, 52, 53, 54), default=49)
    args = parser.parse_args()
    if not all(re.fullmatch("[a-f0-9]{64}", part) for part in (args.manifest_sha256, args.images_sha256)):
        parser.error("expected two independently supplied SHA-256 checksums")
    signal.signal(signal.SIGTERM, rehearsal.interrupt)
    try:
        run(args.manifest_sha256, args.images_sha256, args.target_schema)
    except ValueError as exc:
        print(f"FAIL: {exc}", file=sys.stderr)
        return 1
    except (OSError, KeyError, subprocess.SubprocessError, KeyboardInterrupt):
        print("FAIL: rehearsal interrupted or invalid inputs; inspect private evidence", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
