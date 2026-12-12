from __future__ import annotations

import unittest
from pathlib import Path

from scripts.check_mobile_client_contract import validate


class MobileClientContractTests(unittest.TestCase):
    def test_openapi_routes_and_cross_platform_fixtures_validate(self) -> None:
        root = Path(__file__).resolve().parents[1]
        summary = validate(root)
        self.assertEqual(summary["version"], "1.0.0-draft.1")
        self.assertEqual(summary["operations"], 10)
        self.assertGreaterEqual(summary["fixtures"], 16)


if __name__ == "__main__":
    unittest.main()
