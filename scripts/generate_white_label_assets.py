#!/usr/bin/env python3
"""Generate deterministic Ghif Android/iOS brand archives and canonical profile."""

from __future__ import annotations

import hashlib
import io
import json
import zipfile
from pathlib import Path

from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parents[1]
REVISION = "2026.12.1"
BRAND = "ghif"
NAVY = (20, 43, 58)
TEAL = (39, 199, 165)
WHITE = (255, 255, 255)


def png_bytes(image: Image.Image) -> bytes:
    output = io.BytesIO()
    image.save(output, format="PNG", optimize=True)
    return output.getvalue()


def render_icon(size: int, transparent: bool = False) -> Image.Image:
    scale = size / 1024
    if transparent:
        image = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    else:
        image = Image.new("RGB", (size, size), NAVY)
        draw = ImageDraw.Draw(image)
        draw.rounded_rectangle(
            tuple(round(v * scale) for v in (56, 56, 968, 968)),
            radius=round(210 * scale), outline=(45, 77, 91),
            width=max(1, round(8 * scale)),
        )
    draw = ImageDraw.Draw(image)
    draw.arc(
        tuple(round(v * scale) for v in (240, 210, 784, 754)),
        start=38, end=322, fill=TEAL + ((255,) if transparent else ()),
        width=max(1, round(78 * scale)),
    )
    draw.rounded_rectangle(
        tuple(round(v * scale) for v in (510, 472, 785, 550)),
        radius=round(39 * scale), fill=TEAL + ((255,) if transparent else ()),
    )
    for bounds in ((410, 430, 466, 590), (490, 382, 546, 638), (570, 445, 626, 575)):
        draw.rounded_rectangle(
            tuple(round(v * scale) for v in bounds),
            radius=round(28 * scale), fill=WHITE + ((255,) if transparent else ()),
        )
    return image


def deterministic_zip(entries: dict[str, bytes | str]) -> bytes:
    output = io.BytesIO()
    with zipfile.ZipFile(output, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=9) as archive:
        for name in sorted(entries, key=lambda value: value.encode("utf-8")):
            value = entries[name]
            payload = value.encode("utf-8") if isinstance(value, str) else value
            info = zipfile.ZipInfo(name, date_time=(1980, 1, 1, 0, 0, 0))
            info.compress_type = zipfile.ZIP_DEFLATED
            info.create_system = 3
            info.external_attr = (0o100644 & 0xFFFF) << 16
            archive.writestr(info, payload, compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)
    return output.getvalue()


def main() -> None:
    android: dict[str, bytes | str] = {}
    for density, dimension in (
        ("mdpi", 48), ("hdpi", 72), ("xhdpi", 96),
        ("xxhdpi", 144), ("xxxhdpi", 192),
    ):
        icon = png_bytes(render_icon(dimension))
        android[f"res/mipmap-{density}/ic_launcher.png"] = icon
        android[f"res/mipmap-{density}/ic_launcher_round.png"] = icon
    android["res/drawable-nodpi/ic_launcher_foreground.png"] = png_bytes(render_icon(432, transparent=True))
    android["res/mipmap-anydpi-v26/ic_launcher.xml"] = """<?xml version="1.0" encoding="utf-8"?>
<adaptive-icon xmlns:android="http://schemas.android.com/apk/res/android">
    <background android:drawable="@color/ghif_launcher_background"/>
    <foreground android:drawable="@drawable/ic_launcher_foreground"/>
</adaptive-icon>
"""
    android["res/values/colors.xml"] = """<?xml version="1.0" encoding="utf-8"?>
<resources><color name="ghif_launcher_background">#142B3A</color></resources>
"""

    icon_png = png_bytes(render_icon(1024))
    icon_manifest = json.dumps({
        "images": [{
            "filename": "AppIcon.png",
            "idiom": "universal",
            "platform": "ios",
            "size": "1024x1024",
        }],
        "info": {"author": "xcode", "version": 1},
    }, indent=2) + "\n"
    ghif_icon_manifest = json.dumps({
        "images": [{
            "filename": "GhifAppIcon.png",
            "idiom": "universal",
            "platform": "ios",
            "size": "1024x1024",
        }],
        "info": {"author": "xcode", "version": 1},
    }, indent=2) + "\n"
    ios: dict[str, bytes | str] = {
        "BrandAssets.xcassets/Contents.json": json.dumps({"info": {"author": "xcode", "version": 1}}, indent=2) + "\n",
        "BrandAssets.xcassets/AppIcon.appiconset/Contents.json": icon_manifest,
        "BrandAssets.xcassets/AppIcon.appiconset/AppIcon.png": icon_png,
        "BrandAssets.xcassets/GhifAppIcon.appiconset/Contents.json": ghif_icon_manifest,
        "BrandAssets.xcassets/GhifAppIcon.appiconset/GhifAppIcon.png": icon_png,
    }

    android_archive = deterministic_zip(android)
    ios_archive = deterministic_zip(ios)
    android_path = f"docs/white-label/assets/ghif-android-{REVISION}.zip"
    ios_path = f"docs/white-label/assets/ghif-ios-{REVISION}.zip"
    (ROOT / android_path).parent.mkdir(parents=True, exist_ok=True)
    (ROOT / android_path).write_bytes(android_archive)
    (ROOT / ios_path).write_bytes(ios_archive)

    profile = {
        "schemaVersion": "ghif.brand-profile/v1",
        "profileRevision": REVISION,
        "brandId": BRAND,
        "displayName": "Ghif",
        "platforms": {
            "android": {"applicationId": "com.mojtabaarvin.ghif"},
            "ios": {
                "bundleIdentifier": "com.mojtabaarvin.ghif",
                "appGroupIdentifier": "group.com.mojtabaarvin.ghif",
                "keychainService": "com.mojtabaarvin.ghif",
                "backgroundSessionIdentifier": "com.mojtabaarvin.ghif.background-upload",
            },
        },
        "palette": {"primary": "#142B3A", "onPrimary": "#FFFFFF", "secondary": "#27C7A5"},
        "assets": {
            "android": {
                "archivePath": android_path,
                "resourceDirectory": "res",
                "sha256": hashlib.sha256(android_archive).hexdigest(),
            },
            "ios": {
                "archivePath": ios_path,
                "assetCatalogPath": "BrandAssets.xcassets",
                "sha256": hashlib.sha256(ios_archive).hexdigest(),
            },
        },
        "features": {
            "identityDevice": False,
            "telemetry": False,
            "push": False,
            "remoteVault": {"enabled": False},
        },
    }
    profile_path = ROOT / "docs/white-label/brand-profile.json"
    profile_path.write_text(json.dumps(profile, indent=2) + "\n", encoding="utf-8")

    android_capabilities = {
        "schemaVersion": "ghif.android-capabilities/v1",
        "capabilityRevision": REVISION,
        "brandProfileRevision": REVISION,
        "brandId": BRAND,
        "capabilities": {
            "shizuku": {
                "packaged": False,
                "runtimeOptInRequired": True,
            },
        },
    }
    capability_path = ROOT / "docs/white-label/android-capability-profile.json"
    capability_path.write_text(json.dumps(android_capabilities, indent=2) + "\n", encoding="utf-8")

    print(json.dumps({
        "profile": str(profile_path.relative_to(ROOT)),
        "android_capability_profile": str(capability_path.relative_to(ROOT)),
        "android_sha256": profile["assets"]["android"]["sha256"],
        "ios_sha256": profile["assets"]["ios"]["sha256"],
    }, indent=2))


if __name__ == "__main__":
    main()
