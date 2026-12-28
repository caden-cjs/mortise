import json
import unittest
from datetime import datetime
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]
FIXTURE = ROOT / "tests/fixtures/identity-authz-v1.json"
CONTRACT = "mortise.identity-authz/1"

COMMON = {"contract", "audience", "caller"}
SHAPES = {
    "identity_request": (COMMON | {"subject"}, COMMON | {"subject", "tenantHint"}),
    "identity_response": (
        COMMON | {"status", "authority", "authorityRevision", "evaluatedAt", "validUntil"},
        COMMON | {"status", "subject", "tenant", "authority", "authorityRevision", "evaluatedAt", "validUntil"},
    ),
    "decision_request": (COMMON | {"subject", "tenant", "action", "resource"}, COMMON | {"subject", "tenant", "action", "resource"}),
    "decision_response": (
        COMMON | {"decision", "subject", "tenant", "action", "resource", "policyRevision", "evaluatedAt", "validUntil"},
        COMMON | {"decision", "subject", "tenant", "action", "resource", "policyRevision", "evaluatedAt", "validUntil"},
    ),
}


def shape_errors(kind, message, context):
    required, allowed = SHAPES[kind]
    errors = []
    if set(message) - allowed:
        errors.append("unknown field")
    if required - set(message):
        errors.append("missing required field")
    if message.get("contract") != CONTRACT:
        errors.append("unknown contract version")
    if message.get("audience") != context["audience"] or message.get("caller") != context["caller"]:
        errors.append("audience/caller binding mismatch")
    for key in ("subject", "tenant", "tenantHint", "authority", "authorityRevision", "policyRevision", "evaluatedAt", "validUntil"):
        if key in message and (not isinstance(message[key], str) or not message[key]):
            errors.append("invalid string field")
    if kind == "identity_response":
        if message.get("status") not in {"mapped", "unmapped"}:
            errors.append("invalid identity status")
        if message.get("status") == "mapped" and not {"subject", "tenant"} <= set(message):
            errors.append("mapped result lacks subject/tenant")
        if message.get("status") == "unmapped" and ({"subject", "tenant"} & set(message)):
            errors.append("unmapped result contains identity")
    if kind.startswith("decision_"):
        if message.get("action") != "show.read":
            errors.append("unsupported action")
        resource = message.get("resource")
        if not isinstance(resource, dict) or set(resource) != {"type", "id"} or resource.get("type") != "show" or not isinstance(resource.get("id"), str) or not resource["id"]:
            errors.append("invalid resource")
        if message.get("tenant") != context["tenant"]:
            errors.append("tenant mismatch or absent")
    if kind == "decision_response" and message.get("decision") not in {"allow", "deny"}:
        errors.append("invalid decision")
    if kind in {"identity_response", "decision_response"}:
        for key in ("evaluatedAt", "validUntil"):
            value = message.get(key)
            if isinstance(value, str):
                try:
                    parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
                    if parsed.tzinfo is None:
                        errors.append("timestamp requires timezone")
                    if key == "evaluatedAt":
                        evaluated = parsed
                    else:
                        expires = parsed
                except ValueError:
                    errors.append("invalid timestamp")
        if "evaluated" in locals() and "expires" in locals() and expires <= evaluated:
            errors.append("validUntil must follow evaluatedAt")
    return errors


class IdentityAuthzContractTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.fixture = json.loads(FIXTURE.read_text(encoding="utf-8"))

    def test_fixture_set_is_versioned_and_deterministic(self):
        self.assertEqual(self.fixture["contract"], CONTRACT)
        self.assertEqual(self.fixture["context"], {
            "audience": "urn:example:media-prod",
            "caller": "urn:example:mortise-prod-1",
            "tenant": "tenant-red",
        })
        names = [case["name"] for case in self.fixture["cases"]]
        self.assertEqual(len(names), len(set(names)))
        self.assertGreaterEqual(sum(case["valid"] for case in self.fixture["cases"]), 5)
        self.assertGreaterEqual(sum(not case["valid"] for case in self.fixture["cases"]), 5)

    def test_json_messages_match_v1_wire_shapes(self):
        context = self.fixture["context"]
        for case in self.fixture["cases"]:
            with self.subTest(case=case["name"]):
                errors = shape_errors(case["kind"], case["message"], context)
                self.assertEqual(not errors, case["valid"], errors or case.get("reason"))
                if not case["valid"]:
                    self.assertTrue(case["reason"])

    def test_service_credential_binding_headers_are_non_secret_metadata(self):
        case = next(case for case in self.fixture["cases"] if case["name"] == "identity-resolve-request")
        headers = case["headers"]
        self.assertEqual(set(headers), {
            "X-Mortise-Audience", "X-Mortise-Caller", "X-Mortise-Credential-Key",
        })
        self.assertEqual(case["authorizationScheme"], "Bearer")
        self.assertEqual(headers["X-Mortise-Audience"], self.fixture["context"]["audience"])
        self.assertEqual(headers["X-Mortise-Caller"], self.fixture["context"]["caller"])
        self.assertNotIn("Bearer ", json.dumps(self.fixture))
        self.assertNotIn("secret", json.dumps(self.fixture).lower())


if __name__ == "__main__":
    unittest.main()
