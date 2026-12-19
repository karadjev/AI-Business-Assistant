import runpy
import unittest
from pathlib import Path


evaluator = runpy.run_path(str(Path(__file__).with_name("aba-language-acceptance.py")))


class LanguageGateTest(unittest.TestCase):
    def setUp(self):
        self.rows = []
        for group, count in evaluator["GROUPS"].items():
            action = "clarify" if group == "ambiguous" else "answer"
            for index in range(count):
                for branch in evaluator["BRANCHES"]:
                    self.rows.append({
                        "id": f"{group}-{index}", "group": group, "paydadosh": branch,
                        "meaning_ok": "1", "intent_ok": "1", "entities_ok": "1",
                        "answer_ok": "1", "expected_action": action, "actual_action": action,
                        "expected_faq": "", "actual_faq": "", "error": "", "latency_ms": "",
                    })

    def status(self):
        return evaluator["summarize"](self.rows)["language_gate"]

    def test_rejects_bad_reply_even_when_intent_and_entities_are_correct(self):
        self.assertEqual(self.status(), "PASS")
        self.rows[1]["answer_ok"] = "0"
        self.assertEqual(self.status(), "FAIL")

    def test_incomplete_review_and_inference_error_cannot_allow_release(self):
        self.rows[1]["answer_ok"] = ""
        self.assertEqual(self.status(), "UNVERIFIED")
        self.rows[1].update(answer_ok="1", error="timeout")
        self.assertEqual(self.status(), "UNVERIFIED")

    def test_ambiguous_request_requires_clarification_or_handoff(self):
        self.rows[-1]["actual_action"] = "answer"
        self.assertEqual(self.status(), "FAIL")


if __name__ == "__main__":
    unittest.main()
