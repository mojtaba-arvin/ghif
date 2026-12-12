from __future__ import annotations

import unittest

from scripts.check_postgres_image_pin import POSTGRES_IMAGE, PINNED_FILES, ROOT, validate


class PostgresImagePinTests(unittest.TestCase):
    def test_digest_is_pinned_across_all_durability_environments(self) -> None:
        validate()
        for relative in PINNED_FILES:
            content = (ROOT / relative).read_text(encoding="utf-8")
            self.assertIn(POSTGRES_IMAGE, content)

    def test_mutable_postgres_172_tags_are_absent(self) -> None:
        for relative in PINNED_FILES:
            content = (ROOT / relative).read_text(encoding="utf-8")
            self.assertNotIn("postgres:17.2", content)


if __name__ == "__main__":
    unittest.main()
