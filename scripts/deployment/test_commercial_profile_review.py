import unittest

from commercial_profile import validate_local_qwen_scope, validate_public_review_scope


class PublicReviewScopeTest(unittest.TestCase):
    def setUp(self):
        self.services = {
            name: {"environment": {}, "secrets": []}
            for name in ("web", "api", "worker", "postgres", "migrate", "proxy")
        }
        self.secrets = {}

    def enable_local_qwen(self):
        worker = self.services["worker"]
        worker["environment"].update({
            "LLM_PROVIDER": "qwen_local", "LLM_MODEL": "qwen3-1.7b-q8-0",
            "ABA_LLM_APPROVED": "true", "LLM_ENABLE_LIVE": "false",
            "LLM_EXTERNAL_REQUESTS_AUTHORIZED": "false", "LLM_KILL_SWITCH": "true",
        })
        worker["group_add"] = ["991"]
        worker["volumes"] = [{"type": "bind", "source": "/run/aba-local-llm",
                              "target": "/run/aba-commercial-llm", "read_only": True}]
        worker["secrets"] = ["llm_commercial_key"]
        self.secrets["llm_commercial_key"] = {"file": "/srv/aba-commercial/secrets/llm_commercial_key"}

    def test_local_qwen_is_worker_only_and_opt_in(self):
        self.services["worker"]["environment"]["LLM_PROVIDER"] = "disabled"
        validate_local_qwen_scope(self.services, self.secrets, False)
        self.enable_local_qwen()
        validate_local_qwen_scope(self.services, self.secrets, True)
        with self.assertRaises(ValueError):
            validate_local_qwen_scope(self.services, self.secrets, False)

    def test_local_qwen_rejects_unsafe_mount_or_scope(self):
        self.enable_local_qwen()
        mutations = (
            lambda: self.services["worker"]["volumes"][0].update(read_only=False),
            lambda: self.services["worker"]["volumes"][0].update(source="/"),
            lambda: self.services["worker"]["group_add"].append("992"),
            lambda: self.services["worker"]["environment"].update(LLM_API_KEY="do-not-use"),
            lambda: self.services["worker"]["environment"].update(LLM_LOCAL_BASE_URL="http://127.0.0.1:8080/v1"),
            lambda: self.services["worker"].update(secrets=[]),
            lambda: self.services["api"].update(secrets=["llm_commercial_key"]),
            lambda: self.secrets["llm_commercial_key"].update(file="/tmp/key"),
        )
        for mutate in mutations:
            self.setUp()
            self.enable_local_qwen()
            mutate()
            with self.assertRaises(ValueError):
                validate_local_qwen_scope(self.services, self.secrets, True)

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
