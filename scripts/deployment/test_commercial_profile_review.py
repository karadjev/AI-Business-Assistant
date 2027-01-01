import unittest

from commercial_profile import validate_public_review_scope


class PublicReviewScopeTest(unittest.TestCase):
    def setUp(self):
        self.services = {
            name: {"environment": {}, "secrets": []}
            for name in ("web", "api", "worker", "postgres", "migrate", "proxy")
        }
        self.secrets = {}

    def enable_web_only(self):
        self.services["web"]["environment"] = {
            "ABA_PUBLIC_REVIEW_MODE": "true",
            "ABA_PUBLIC_SELLER_FILE": "/run/secrets/public_seller",
        }
        self.services["web"]["secrets"] = ["public_seller"]
        self.secrets["public_seller"] = {"file": "/srv/aba-commercial/secrets/public_seller"}

    def test_closed_profile_and_web_only_review_pass(self):
        validate_public_review_scope(self.services, self.secrets, False)
        self.enable_web_only()
        validate_public_review_scope(self.services, self.secrets, True)

    def test_missing_secret_wrong_path_and_api_mount_block(self):
        self.enable_web_only()
        for mutation in (
            lambda: self.services["web"]["environment"].update(ABA_PUBLIC_SELLER_FILE="/tmp/seller.json"),
            lambda: self.services["api"].update(secrets=["public_seller"]),
            lambda: self.secrets.clear(),
        ):
            self.setUp()
            self.enable_web_only()
            mutation()
            with self.assertRaises(ValueError):
                validate_public_review_scope(self.services, self.secrets, True)

    def test_override_requires_explicit_review_mode(self):
        self.enable_web_only()
        with self.assertRaises(ValueError):
            validate_public_review_scope(self.services, self.secrets, False)


if __name__ == "__main__":
    unittest.main()
