from __future__ import annotations

import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path


class CommitHookTests(unittest.TestCase):
    def test_installed_hook_accepts_valid_and_rejects_invalid_messages(self) -> None:
        source_root = Path(__file__).resolve().parents[1]
        with tempfile.TemporaryDirectory() as temporary:
            repo = Path(temporary)
            shutil.copytree(source_root / ".githooks", repo / ".githooks")
            shutil.copytree(source_root / "scripts", repo / "scripts")

            def git(*args: str, check: bool = True) -> subprocess.CompletedProcess[str]:
                return subprocess.run(
                    ["git", *args], cwd=repo, capture_output=True, text=True,
                    check=check,
                )

            git("init", "-q")
            git("config", "user.name", "Ghif Test")
            git("config", "user.email", "ghif-test@example.invalid")
            git("config", "core.hooksPath", ".githooks")
            (repo / "sample.txt").write_text("first\n")
            git("add", "sample.txt")
            valid = git("commit", "-m", "feat(test): add a valid fixture", check=False)
            self.assertEqual(valid.returncode, 0, valid.stderr)

            (repo / "sample.txt").write_text("second\n")
            git("add", "sample.txt")
            invalid = git("commit", "-m", "updates", check=False)
            self.assertNotEqual(invalid.returncode, 0)
            self.assertIn("Invalid commit message", invalid.stderr)


if __name__ == "__main__":
    unittest.main()
