import contextlib
import io
import unittest
from unittest.mock import patch

import rehearsal_scope as scope


PROJECT = "aba-private-restore-abcdef123456"
ACTIVE = "aba-private-staging"
VOLUME = "aba-private-restore-012345abcdef_database"


def resource(**fields):
    row = dict(id="original", project=None, service=None, volumes=(), networks=(),
               running=False, internal=False, published=False)
    row.update(fields)
    return row


class RehearsalScopeTest(unittest.TestCase):
    def setUp(self):
        self.existing = {
            ("container", ACTIVE + "-postgres-1"): resource(
                project=ACTIVE, service="postgres", running=True, volumes=(VOLUME,)),
            ("volume", VOLUME): resource(project="aba-private-restore-012345abcdef"),
            ("container", "aba-private-restore-old-postgres-1"): resource(
                project="aba-private-restore-old", service="postgres"),
            ("network", "aba-private-restore-old_private"): resource(
                project="aba-private-restore-old", internal=True),
        }

    def test_active_and_historical_resources_are_preserved(self):
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            scope.describe(self.existing, ACTIVE, VOLUME)
        self.assertIn("ACTIVE_DATABASE", output.getvalue())
        self.assertIn("RESTORE_PROJECT", output.getvalue())
        scope.require_free(self.existing, PROJECT)
        scope.verify_preserved(self.existing, self.existing)

    def test_name_or_label_or_attachment_collision(self):
        for key, row in (
            (("container", PROJECT + "-postgres-1"), resource()),
            (("volume", PROJECT + "_database"), resource()),
            (("network", PROJECT + "_private"), resource()),
            (("container", "renamed"), resource(project=PROJECT)),
            (("container", "other"), resource(volumes=(PROJECT + "_database",))),
            (("container", "another"), resource(networks=(PROJECT + "_private",))),
        ):
            with self.subTest(key=key), self.assertRaisesRegex(ValueError, "collision"):
                scope.require_free({**self.existing, key: row}, PROJECT)

    def test_duplicate_project_tags_refused(self):
        with patch.object(scope, "inventory", return_value=self.existing), patch.object(
            scope.uuid, "uuid4", return_value=scope.uuid.UUID(int=0)
        ), contextlib.redirect_stdout(io.StringIO()):
            with self.assertRaisesRegex(ValueError, "rollback project collision"):
                scope.reserve(ACTIVE, VOLUME)

    def test_cleanup_refuses_existing_or_foreign_resource(self):
        base = ["docker", "compose", "-p", PROJECT]
        with patch.object(scope, "invoke") as invoke:
            for current in (
                {**self.existing, ("volume", PROJECT + "_database"): resource(project=ACTIVE)},
                {**self.existing, ("container", PROJECT + "-postgres-1"): resource(
                    project=PROJECT, service="postgres", volumes=(VOLUME,))},
                {**self.existing, ("volume", VOLUME): resource(id="changed")},
            ):
                with patch.object(scope, "inventory", return_value=current):
                    with self.assertRaises(ValueError):
                        scope.cleanup(self.existing, base)
            invoke.assert_not_called()

    def test_cleanup_only_uses_new_project(self):
        base = ["docker", "compose", "-p", PROJECT]
        current = {**self.existing, ("volume", PROJECT + "_database"): resource(project=PROJECT)}
        with patch.object(scope, "inventory", side_effect=[current, self.existing]), patch.object(
            scope, "invoke"
        ) as invoke:
            scope.cleanup(self.existing, base)
        invoke.assert_called_once_with(base + ["down", "-v"], timeout=120)
