from __future__ import annotations

import hashlib
import importlib.util
import json
import tempfile
import unittest
import zipfile
from pathlib import Path

from jsonschema import Draft202012Validator


ROOT = Path(__file__).resolve().parents[1]
GENERATOR_PATH = ROOT / "scripts" / "generate_white_label_assets.py"
SCHEMA_PATH = ROOT / "docs" / "white-label" / "brand-profile.schema.json"


def load_generator():
    spec = importlib.util.spec_from_file_location("ghif_brand_generator", GENERATOR_PATH)
    if spec is None or spec.loader is None:
        raise RuntimeError("could not load Ghif brand asset generator")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class WhiteLabelGeneratorTests(unittest.TestCase):
    def test_generation_is_deterministic_and_matches_canonical_profile(self) -> None:
        generator = load_generator()
        schema = json.loads(SCHEMA_PATH.read_text(encoding="utf-8"))

        with tempfile.TemporaryDirectory() as temporary:
            output_root = Path(temporary)
            generator.ROOT = output_root
            generator.main()

            profile_path = output_root / "docs/white-label/brand-profile.json"
            profile_bytes = profile_path.read_bytes()
            profile = json.loads(profile_bytes)
            errors = list(Draft202012Validator(schema).iter_errors(profile))
            self.assertEqual(errors, [])

            android_path = output_root / profile["assets"]["android"]["archivePath"]
            ios_path = output_root / profile["assets"]["ios"]["archivePath"]
            android_bytes = android_path.read_bytes()
            ios_bytes = ios_path.read_bytes()
            self.assertEqual(
                hashlib.sha256(android_bytes).hexdigest(),
                profile["assets"]["android"]["sha256"],
            )
            self.assertEqual(
                hashlib.sha256(ios_bytes).hexdigest(),
                profile["assets"]["ios"]["sha256"],
            )

            with zipfile.ZipFile(android_path) as archive:
                android_names = set(archive.namelist())
            self.assertIn("res/mipmap-anydpi-v26/ic_launcher.xml", android_names)
            self.assertIn("res/drawable-nodpi/ic_launcher_foreground.png", android_names)
            for density in ("mdpi", "hdpi", "xhdpi", "xxhdpi", "xxxhdpi"):
                self.assertIn(f"res/mipmap-{density}/ic_launcher.png", android_names)

            with zipfile.ZipFile(ios_path) as archive:
                ios_names = set(archive.namelist())
            self.assertIn("BrandAssets.xcassets/Contents.json", ios_names)
            self.assertIn(
                "BrandAssets.xcassets/AppIcon.appiconset/AppIcon.png",
                ios_names,
            )
            self.assertIn(
                "BrandAssets.xcassets/GhifAppIcon.appiconset/GhifAppIcon.png",
                ios_names,
            )

            first_android = android_bytes
            first_ios = ios_bytes
            first_profile = profile_bytes
            generator.main()
            self.assertEqual(android_path.read_bytes(), first_android)
            self.assertEqual(ios_path.read_bytes(), first_ios)
            self.assertEqual(profile_path.read_bytes(), first_profile)


if __name__ == "__main__":
    unittest.main()
