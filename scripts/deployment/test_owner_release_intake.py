import os
import io
from pathlib import Path
import tempfile
import unittest

from owner_release_intake import APPROVALS, prompt_validated, save, validate


class OwnerReleaseIntakeTest(unittest.TestCase):
    def setUp(self):
        digits = list(map(int, "9900000000"))
        for weights in ((7, 2, 4, 10, 3, 5, 9, 4, 6, 8), (3, 7, 2, 4, 10, 3, 5, 9, 4, 6, 8)):
            digits.append(sum(d * w for d, w in zip(digits, weights)) % 11 % 10)
        self.value = {
            "seller_status": "self_employed_natural_person_no_ip",
            "seller_status_evidence_verified": "no",
            "full_name": "Тестовый Продавец",
            "inn": "".join(map(str, digits)),
            "business_email": "seller@example.test",
            "support_email": "support@example.test",
            "privacy_email": "privacy@example.test",
            "business_phone": "",
            "public_address_decision": "ask_yookassa",
            "public_contact_address": "",
            "approvals": {key: "no" for key in APPROVALS},
        }

    def test_synthetic_intake_is_private_and_contains_no_ogrnip_or_secret(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory).resolve() / "private" / "intake.json"
            save(path, self.value)
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            raw = path.read_text()
            self.assertNotIn("ogrnip", raw.lower())
            self.assertNotIn("token", raw.lower())

    def test_public_record_is_created_only_after_three_explicit_approvals(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory).resolve() / "private" / "intake.json"
            self.value["seller_status_evidence_verified"] = "yes"
            for key in APPROVALS:
                if key.startswith("legal_"):
                    self.value["approvals"][key] = "yes"
            self.value["approvals"]["publish_yookassa_review_pages_after_legal_review"] = "yes"
            saved = save(path, self.value)
            self.assertEqual(len(saved), 2)
            seller = Path(directory) / "private" / "public-seller.json"
            self.assertEqual(seller.stat().st_mode & 0o777, 0o600)
            self.assertIn('"status":"self_employed"', seller.read_text())
            self.assertNotIn("ogrnip", seller.read_text().lower())

    def test_address_is_published_only_after_explicit_address_and_review_approval(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory).resolve() / "private" / "intake.json"
            self.value["seller_status_evidence_verified"] = "yes"
            self.value["public_address_decision"] = "approved_address"
            self.value["public_contact_address"] = "Тестовая улица, 1"
            for key in APPROVALS:
                if key.startswith("legal_"):
                    self.value["approvals"][key] = "yes"
            self.value["approvals"]["publish_yookassa_review_pages_after_legal_review"] = "yes"
            save(path, self.value)
            seller = (Path(directory) / "private" / "public-seller.json").read_text()
            self.assertIn('"publicAddress":"Тестовая улица, 1"', seller)
        self.value["public_contact_address"] = ""
        with self.assertRaises(ValueError):
            validate(self.value)

    def test_public_record_is_not_created_with_incomplete_approvals(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory).resolve() / "private" / "intake.json"
            save(path, self.value)
            self.assertFalse((Path(directory) / "private" / "public-seller.json").exists())

    def test_existing_or_symlinked_destination_is_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory).resolve()
            outside = base / "outside"
            outside.mkdir(mode=0o700)
            link = base / "link"
            link.symlink_to(outside, target_is_directory=True)
            path = link / "intake.json"
            with self.assertRaises(ValueError):
                save(path, self.value)

    def test_existing_file_and_missing_approvals_fail_without_overwrite(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory).resolve() / "private" / "intake.json"
            save(path, self.value)
            before = path.read_bytes()
            with self.assertRaises(FileExistsError):
                save(path, self.value)
            self.assertEqual(path.read_bytes(), before)
        incomplete = dict(self.value, approvals={})
        with self.assertRaises(ValueError):
            validate(incomplete)

    def test_invalid_field_retries_without_losing_other_in_memory_answers(self):
        attempts = iter(("wrong", self.value["inn"]))
        messages = io.StringIO()
        result = prompt_validated("inn", "ИНН (12 цифр)", self.value, lambda _: next(attempts), messages)
        self.assertEqual(result, self.value["inn"])
        self.assertEqual(messages.getvalue().count("Поле «"), 1)
        self.assertIn("ИНН (12 цифр)", messages.getvalue())
        self.assertIn("нужен корректный ИНН", messages.getvalue())
        self.assertNotIn("wrong", messages.getvalue())
        self.assertEqual(self.value["business_email"], "seller@example.test")

    def test_cross_field_address_error_retries_only_the_address(self):
        attempts = iter(("", "Тестовая улица, 1"))
        messages = io.StringIO()
        value = dict(self.value, public_address_decision="approved_address")
        result = prompt_validated("public_contact_address", "Публичный адрес", value, lambda _: next(attempts), messages)
        self.assertEqual(result, "Тестовая улица, 1")
        self.assertEqual(messages.getvalue().count("Поле «"), 1)
        self.assertIn("public_contact_address", messages.getvalue())
        self.assertIn("public_address_decision", messages.getvalue())


if __name__ == "__main__":
    unittest.main()
