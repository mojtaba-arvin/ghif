from __future__ import annotations

import hashlib
import json
import tempfile
import unittest
import zipfile
import struct
import zlib
from pathlib import Path

from scripts.check_white_label_contract import ContractError, validate_contract


def png_chunk(kind: bytes, data: bytes) -> bytes:
    payload = kind + data
    return len(data).to_bytes(4, "big") + payload + (zlib.crc32(payload) & 0xFFFFFFFF).to_bytes(4, "big")


def png_1024_rgb() -> bytes:
    header = struct.pack(">IIBBBBB", 1024, 1024, 8, 2, 0, 0, 0)
    pixels = zlib.compress(b"\x00" + bytes(1024 * 3))
    return (
        b"\x89PNG\r\n\x1a\n"
        + png_chunk(b"IHDR", header)
        + png_chunk(b"IDAT", pixels)
        + png_chunk(b"IEND", b"")
    )

class WhiteLabelContractTests(unittest.TestCase):
    def setUp(self) -> None:
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        (self.root / "docs/white-label").mkdir(parents=True)
        schema_root = Path(__file__).resolve().parents[1] / "docs/white-label"
        (self.root / "docs/white-label/brand-profile.schema.json").write_bytes(
            (schema_root / "brand-profile.schema.json").read_bytes()
        )
        (self.root / "docs/white-label/android-capability-profile.schema.json").write_bytes(
            (schema_root / "android-capability-profile.schema.json").read_bytes()
        )

    def tearDown(self) -> None:
        self.temp.cleanup()

    def _archive(self, relative: str, entries: dict[str, bytes]) -> str:
        path = self.root / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        with zipfile.ZipFile(path, "w", compression=zipfile.ZIP_DEFLATED) as archive:
            for name, data in entries.items():
                archive.writestr(name, data)
        return hashlib.sha256(path.read_bytes()).hexdigest()

    def _publish_profile(self, android_digest: str, ios_digest: str) -> None:
        profile = {
            "schemaVersion": "ghif.brand-profile/v1",
            "profileRevision": "2026.12.1",
            "brandId": "ghif",
            "displayName": "Ghif Test",
            "platforms": {
                "android": {"applicationId": "com.example.ghif"},
                "ios": {
                    "bundleIdentifier": "com.example.ghif",
                    "appGroupIdentifier": "group.com.example.ghif",
                    "keychainService": "com.example.ghif.keychain",
                    "backgroundSessionIdentifier": "com.example.ghif.background",
                },
            },
            "palette": {
                "primary": "#112233",
                "onPrimary": "#FFFFFF",
                "secondary": "#445566",
            },
            "assets": {
                "android": {
                    "archivePath": "assets/ghif-android.zip",
                    "resourceDirectory": "res",
                    "sha256": android_digest,
                },
                "ios": {
                    "archivePath": "assets/ghif-ios.zip",
                    "assetCatalogPath": "BrandAssets.xcassets",
                    "sha256": ios_digest,
                },
            },
            "features": {
                "identityDevice": False,
                "telemetry": False,
                "push": False,
                "remoteVault": {"enabled": False},
            },
        }
        (self.root / "docs/white-label/brand-profile.json").write_text(
            json.dumps(profile), encoding="utf-8"
        )
        capability_profile = {
            "schemaVersion": "ghif.android-capabilities/v1",
            "capabilityRevision": "2026.12.1",
            "brandProfileRevision": "2026.12.1",
            "brandId": "ghif",
            "capabilities": {
                "shizuku": {"packaged": False, "runtimeOptInRequired": True}
            },
        }
        (self.root / "docs/white-label/android-capability-profile.json").write_text(
            json.dumps(capability_profile), encoding="utf-8"
        )

    def _archives(self) -> tuple[str, str]:
        android = {
            "res/mipmap-anydpi-v26/ic_launcher.xml": b"<adaptive-icon><background/><foreground/></adaptive-icon>",
        }
        for density in ("mdpi", "hdpi", "xhdpi", "xxhdpi", "xxxhdpi"):
            android[f"res/mipmap-{density}/ic_launcher.png"] = b"icon"
        android_digest = self._archive("assets/ghif-android.zip", android)

        ios_manifest = {
            "images": [{"filename": "AppIcon.png", "idiom": "universal", "platform": "ios", "size": "1024x1024"}],
            "info": {"author": "xcode", "version": 1},
        }
        ios = {
            "BrandAssets.xcassets/AppIcon.appiconset/Contents.json": json.dumps(ios_manifest).encode(),
            "BrandAssets.xcassets/AppIcon.appiconset/AppIcon.png": png_1024_rgb(),
        }
        ios_digest = self._archive("assets/ghif-ios.zip", ios)
        return android_digest, ios_digest

    def test_schema_only_checkout_is_valid_but_not_production_ready(self) -> None:
        self.assertIn("not yet published", validate_contract(self.root))
        with self.assertRaisesRegex(ContractError, "production profile is required"):
            validate_contract(self.root, require_profile=True)

    def test_valid_synthetic_profile_and_archives(self) -> None:
        self._publish_profile(*self._archives())
        self.assertIn("Android capability schemas", validate_contract(self.root))

    def test_archive_digest_mismatch_fails_closed(self) -> None:
        android_digest, ios_digest = self._archives()
        self._publish_profile("0" * 64, ios_digest)
        with self.assertRaisesRegex(ContractError, "SHA-256 mismatch"):
            validate_contract(self.root)

    def test_synthetic_profile_keeps_shizuku_disabled_by_default(self) -> None:
        self._publish_profile(*self._archives())
        capability = json.loads(
            (self.root / "docs/white-label/android-capability-profile.json").read_text(encoding="utf-8")
        )
        self.assertFalse(capability["capabilities"]["shizuku"]["packaged"])
        self.assertTrue(capability["capabilities"]["shizuku"]["runtimeOptInRequired"])
        self.assertIn("Android capability schemas", validate_contract(self.root))

    def test_android_capability_schema_default_remains_disabled(self) -> None:
        root = Path(__file__).resolve().parents[1]
        schema = json.loads(
            (root / "docs/white-label/android-capability-profile.schema.json").read_text(encoding="utf-8")
        )
        default = schema["properties"]["capabilities"]["properties"]["shizuku"]["properties"]["packaged"]["default"]
        self.assertIs(default, False)

    def test_canonical_android_capability_profile_explicitly_selects_shizuku(self) -> None:
        root = Path(__file__).resolve().parents[1]
        brand = json.loads(
            (root / "docs/white-label/brand-profile.json").read_text(encoding="utf-8")
        )
        capability = json.loads(
            (root / "docs/white-label/android-capability-profile.json").read_text(encoding="utf-8")
        )
        self.assertEqual(capability["brandProfileRevision"], brand["profileRevision"])
        self.assertTrue(capability["capabilities"]["shizuku"]["packaged"])
        self.assertTrue(capability["capabilities"]["shizuku"]["runtimeOptInRequired"])
        self.assertIn("Android capability schemas", validate_contract(root))

    def test_android_capability_revision_must_match_brand_profile(self) -> None:
        self._publish_profile(*self._archives())
        path = self.root / "docs/white-label/android-capability-profile.json"
        capability = json.loads(path.read_text(encoding="utf-8"))
        capability["brandProfileRevision"] = "2026.12.2"
        path.write_text(json.dumps(capability), encoding="utf-8")
        with self.assertRaisesRegex(ContractError, "revision does not match"):
            validate_contract(self.root)

    def test_unknown_android_capability_fields_are_rejected(self) -> None:
        self._publish_profile(*self._archives())
        path = self.root / "docs/white-label/android-capability-profile.json"
        capability = json.loads(path.read_text(encoding="utf-8"))
        capability["capabilities"]["shizuku"]["unreviewed"] = True
        path.write_text(json.dumps(capability), encoding="utf-8")
        with self.assertRaisesRegex(ContractError, "Android capability profile does not satisfy"):
            validate_contract(self.root)

    def test_unknown_profile_fields_are_rejected(self) -> None:
        android_digest, ios_digest = self._archives()
        self._publish_profile(android_digest, ios_digest)
        profile_path = self.root / "docs/white-label/brand-profile.json"
        profile = json.loads(profile_path.read_text(encoding="utf-8"))
        profile["unreviewed"] = True
        profile_path.write_text(json.dumps(profile), encoding="utf-8")
        with self.assertRaisesRegex(ContractError, "does not satisfy the canonical schema"):
            validate_contract(self.root)


if __name__ == "__main__":
    unittest.main()
