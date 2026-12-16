from __future__ import annotations

import unittest
from pathlib import Path

from scripts.check_mobile_client_contract import validate


class MobileClientContractTests(unittest.TestCase):
    def test_openapi_routes_and_cross_platform_fixtures_validate(self) -> None:
        root = Path(__file__).resolve().parents[1]
        summary = validate(root)
        self.assertEqual(summary["version"], "1.0.0")
        self.assertEqual(summary["operations"], 25)
        self.assertGreaterEqual(summary["fixtures"], 30)

    def test_stable_contract_publishes_runtime_and_compatibility_requirements(self) -> None:
        import yaml

        root = Path(__file__).resolve().parents[1]
        spec = yaml.safe_load((root / "docs/contracts/MOBILE_CLIENT_API_V1.yaml").read_text(encoding="utf-8"))
        runtime = spec["x-ghif-runtime"]
        auth = runtime["authentication"]
        self.assertFalse(auth["enabled_by_default"])
        self.assertEqual(auth["enable_variable"], "GHIF_AUTH_ENABLED")
        self.assertIn("GHIF_KAVENEGAR_API_KEY", auth["required_environment"])
        self.assertEqual(auth["otp_provider"]["challenge_ttl"], "PT5M")
        self.assertEqual(auth["tokens"]["access_token_ttl"], "PT15M")
        self.assertEqual(runtime["compatibility"]["path_prefix"], "/v1")
        self.assertIn("additive-only", runtime["compatibility"]["policy"])


if __name__ == "__main__":
    unittest.main()
