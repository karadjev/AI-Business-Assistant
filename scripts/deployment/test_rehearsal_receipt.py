import contextlib
import hashlib
from importlib.machinery import SourceFileLoader
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

import legal_rehearsal


runner = SourceFileLoader(
    "aba027_receipt_runner", str(Path(__file__).with_name("aba027-rehearse.py"))
).load_module()


class ReceiptTest(unittest.TestCase):
    def test_complete_receipt_after_legal_check_and_rollback(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            evidence = root / "evidence"
            evidence.mkdir()
            backup = evidence / "active.dump"
            backup.write_bytes(b"synthetic backup")
            checksum = hashlib.sha256(backup.read_bytes()).hexdigest()
            backup.with_suffix(".dump.sha256").write_text(checksum)
            image = root / "images.tar"
            image.write_bytes(b"synthetic images")
            manifest = {
                "database_schema": 54, "status": "PACKAGE_ONLY_NOT_DEPLOYMENT_GO",
                "files": {}, "images": {}, "release": "test",
            }
            (root / "manifest.json").write_text(json.dumps(manifest))
            manifest_sha = runner.digest(root / "manifest.json")
            record = {"manifest_sha256": "a" * 64, "database_schema": 46,
                      "postgres_active_volume": "test_database"}
            base = ["docker", "compose", "--env-file", "env", "-f", "compose", "-f", "override"]
            active = SimpleNamespace(PROJECT="aba-private-staging",
                                     load=lambda: (record, base, root, manifest), check_live=lambda *_: None)
            tags = ("012345abcdef", "abcdef012345")
            source = dict(schema=46, goose=46, forced=10, unforced=0, restricted=True)
            migrated = dict(source, schema=54, goose=54, forced=11)
            legal_calls = []

            def legal_check(ops, clone):
                legal_calls.append(clone[-1])

            def restore(candidate, env, archive, tag, projects):
                project = ["docker", "compose", "-p", runner.rehearsal_scope.PREFIX + tag]
                projects.append(project)
                return project, manifest

            rehearsal = SimpleNamespace(
                ACTIVE_GUARD=root / "guard", release_path=lambda *_: root, backup_args=lambda *_: [],
                snapshot=Mock(side_effect=[source, source, migrated, source, source]),
                restore=restore, rls=lambda _: None,
            )
            scope = SimpleNamespace(
                PREFIX="aba-private-restore-", reserve=lambda *_: ({"original": 1}, tags),
                inventory=lambda: {}, require_free=lambda *_: None, verify_scope=lambda *_: None,
                cleanup=lambda *_: None, verify_preserved=lambda *_: None,
            )
            with patch.object(runner, "rehearsal", rehearsal), patch.object(runner, "rehearsal_scope", scope), \
                 patch.object(runner, "SourceFileLoader") as loader, patch.object(runner, "protected", Path), \
                 patch.object(runner, "invoke", return_value="{}"), patch.object(runner, "start_clone"), \
                 patch.object(runner, "catalog"), patch.object(runner, "fingerprints", return_value={}), \
                 patch.object(runner, "clone_env"), \
                 patch.object(runner.prepare, "generate_secrets"), patch.object(runner.os, "geteuid", return_value=0), \
                 patch.object(runner.os, "umask"), patch.dict(runner.os.environ, {}, clear=True), \
                 patch.object(runner.tempfile, "mkdtemp", return_value=str(evidence)), \
                 patch.object(runner.tempfile, "TemporaryDirectory", return_value=contextlib.nullcontext(temp)), \
                 patch.object(legal_rehearsal, "check", legal_check):
                loader.return_value.load_module.return_value = active
                runner.run(manifest_sha, runner.digest(image), 54)
                self.assertEqual(legal_calls, [scope.PREFIX + tags[0]])
            self.assertEqual(json.loads((evidence / "rehearsal.json").read_bytes()), {
                "source_manifest": "a" * 64, "candidate_manifest": manifest_sha,
                "source_schema": 46, "target_schema": 54, "backup_sha256": checksum,
                "restore": "pass", "rollback": "pass", "api_worker_pricing": "pass",
                "projects": [scope.PREFIX + tag for tag in tags], "preserved_resources": 1,
            })
            self.assertFalse((evidence / "rehearsal.json.tmp").exists())
