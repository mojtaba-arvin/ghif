#!/usr/bin/env python3
"""Validate the Ghif-owned mobile white-label profile and immutable asset archives."""

from __future__ import annotations

import argparse
import hashlib
import json
import re
import struct
import sys
import zipfile
import zlib
from pathlib import Path, PurePosixPath

from jsonschema import Draft202012Validator


MAX_ARCHIVE_BYTES = 100 * 1024 * 1024
MAX_EXPANDED_BYTES = 250 * 1024 * 1024
MAX_ENTRY_BYTES = 50 * 1024 * 1024
MAX_ENTRIES = 2000


class ContractError(ValueError):
    pass


def _safe_archive_path(value: str) -> PurePosixPath:
    if not isinstance(value, str) or not value or "\\" in value:
        raise ContractError("archive paths must be non-empty POSIX-relative paths")
    path = PurePosixPath(value)
    if path.is_absolute() or any(part in ("", ".", "..") for part in value.split("/")):
        raise ContractError(f"unsafe archive path: {value!r}")
    if re.match(r"^[A-Za-z]:", value):
        raise ContractError(f"drive-qualified archive path: {value!r}")
    return path


def _read_png_header(data: bytes) -> tuple[int, int, int, bool]:
    signature = b"\x89PNG\r\n\x1a\n"
    if len(data) < 33 or data[:8] != signature:
        raise ContractError("invalid or truncated PNG")
    offset = 8
    width = height = color_type = None
    saw_idat = saw_iend = saw_transparency = False
    while offset + 12 <= len(data):
        length = struct.unpack(">I", data[offset:offset + 4])[0]
        chunk_type = data[offset + 4:offset + 8]
        end = offset + 12 + length
        if end > len(data):
            raise ContractError("truncated PNG chunk")
        chunk_data = data[offset + 8:offset + 8 + length]
        expected_crc = struct.unpack(">I", data[offset + 8 + length:end])[0]
        if zlib.crc32(chunk_type + chunk_data) & 0xFFFFFFFF != expected_crc:
            raise ContractError("PNG chunk checksum mismatch")
        if chunk_type == b"IHDR":
            if width is not None or length != 13:
                raise ContractError("PNG must contain exactly one valid IHDR chunk")
            width, height, bit_depth, color_type, compression, filtering, interlace = struct.unpack(">IIBBBBB", chunk_data)
            if width <= 0 or height <= 0 or compression != 0 or filtering != 0 or interlace not in (0, 1):
                raise ContractError("invalid PNG IHDR values")
        elif chunk_type == b"IDAT":
            saw_idat = True
        elif chunk_type == b"tRNS":
            saw_transparency = True
        elif chunk_type == b"IEND":
            if length != 0:
                raise ContractError("invalid PNG IEND chunk")
            saw_iend = True
            offset = end
            break
        offset = end
    if width is None or not saw_idat or not saw_iend or offset != len(data):
        raise ContractError("PNG is missing required chunks or has trailing bytes")
    return width, height, color_type, saw_transparency
def _validate_zip(path: Path, expected_digest: str) -> set[str]:
    if not path.is_file() or path.is_symlink():
        raise ContractError(f"asset archive is missing or is a symlink: {path}")
    if path.stat().st_size > MAX_ARCHIVE_BYTES:
        raise ContractError(f"asset archive exceeds {MAX_ARCHIVE_BYTES} bytes: {path}")
    digest = hashlib.sha256(path.read_bytes()).hexdigest()
    if digest != expected_digest:
        raise ContractError(f"SHA-256 mismatch for {path}: expected {expected_digest}, got {digest}")

    names: set[str] = set()
    normalized: set[str] = set()
    expanded = 0
    with zipfile.ZipFile(path) as archive:
        if archive.comment:
            raise ContractError(f"ZIP archive comment is not allowed: {path}")
        entries = archive.infolist()
        if not entries or len(entries) > MAX_ENTRIES:
            raise ContractError(f"ZIP entry count must be between 1 and {MAX_ENTRIES}: {path}")
        for info in entries:
            name = info.filename
            safe = _safe_archive_path(name.rstrip("/"))
            canonical = safe.as_posix().rstrip("/")
            if canonical in normalized:
                raise ContractError(f"duplicate normalized ZIP path: {name}")
            normalized.add(canonical)
            mode = (info.external_attr >> 16) & 0xFFFF
            file_type = mode & 0o170000
            if file_type == 0o120000:
                raise ContractError(f"symlink entry is forbidden: {name}")
            if file_type not in (0, 0o040000, 0o100000):
                raise ContractError(f"special ZIP entry is forbidden: {name}")
            if info.flag_bits & 0x1:
                raise ContractError(f"encrypted ZIP entry is forbidden: {name}")
            if info.compress_type not in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED):
                raise ContractError(f"unsupported ZIP compression method: {name}")
            if info.file_size > MAX_ENTRY_BYTES:
                raise ContractError(f"ZIP entry exceeds {MAX_ENTRY_BYTES} bytes: {name}")
            expanded += info.file_size
            if expanded > MAX_EXPANDED_BYTES:
                raise ContractError(f"expanded ZIP exceeds {MAX_EXPANDED_BYTES} bytes: {path}")
            if info.comment:
                raise ContractError(f"per-entry ZIP comment is forbidden: {name}")
            names.add(canonical)
    return names


def _inside_archive(names: set[str], directory: str) -> list[str]:
    root = _safe_archive_path(directory).as_posix().rstrip("/")
    matches = [name for name in names if name == root or name.startswith(root + "/")]
    if not matches:
        raise ContractError(f"archive does not contain declared resource path: {directory}")
    return matches


def _validate_android_assets(archive_path: Path, names: set[str], resource_directory: str) -> None:
    root = _safe_archive_path(resource_directory).as_posix().rstrip("/")
    files = [name[len(root) + 1:] for name in names if name.startswith(root + "/")]
    adaptive = [
        name for name in files
        if name.startswith("mipmap-anydpi-v26/") and name.endswith(".xml")
    ]
    if not adaptive:
        raise ContractError("Android archive must include an adaptive launcher XML under mipmap-anydpi-v26/")
    density_dirs = ("mipmap-mdpi/", "mipmap-hdpi/", "mipmap-xhdpi/", "mipmap-xxhdpi/", "mipmap-xxxhdpi/")
    missing = [directory for directory in density_dirs if not any(
        name.startswith(directory) and name.lower().endswith(".png") for name in files
    )]
    if missing:
        raise ContractError("Android archive is missing density fallback PNGs: " + ", ".join(missing))


def _validate_ios_assets(archive_path: Path, names: set[str], asset_catalog_path: str) -> None:
    root = _safe_archive_path(asset_catalog_path).as_posix().rstrip("/")
    _inside_archive(names, root + "/AppIcon.appiconset")
    contents = root + "/AppIcon.appiconset/Contents.json"
    if contents not in names:
        raise ContractError("iOS AppIcon.appiconset must contain Contents.json")
    with zipfile.ZipFile(archive_path) as archive:
        try:
            manifest = json.loads(archive.read(contents))
        except (KeyError, json.JSONDecodeError) as exc:
            raise ContractError("iOS AppIcon Contents.json is invalid") from exc
        images = manifest.get("images", [])
        filenames = {
            image.get("filename") for image in images
            if isinstance(image, dict) and isinstance(image.get("filename"), str)
        }
        if not filenames:
            raise ContractError("iOS AppIcon Contents.json must reference icon image files")
        valid_opaque_icon = False
        for filename in filenames:
            entry = root + "/AppIcon.appiconset/" + _safe_archive_path(filename).as_posix()
            if entry not in names:
                raise ContractError(f"iOS AppIcon references a missing file: {filename}")
            data = archive.read(entry)
            width, height, color_type, has_transparency = _read_png_header(data)
            if width == 1024 and height == 1024 and color_type in (0, 2) and not has_transparency:
                valid_opaque_icon = True
        if not valid_opaque_icon:
            raise ContractError("iOS AppIcon must include an opaque 1024x1024 PNG (grayscale or RGB, no alpha channel)")


def validate_contract(root: Path, require_profile: bool = False) -> str:
    schema_path = root / "docs/white-label/brand-profile.schema.json"
    profile_path = root / "docs/white-label/brand-profile.json"
    capability_schema_path = root / "docs/white-label/android-capability-profile.schema.json"
    capability_profile_path = root / "docs/white-label/android-capability-profile.json"
    try:
        schema = json.loads(schema_path.read_text(encoding="utf-8"))
        capability_schema = json.loads(capability_schema_path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise ContractError(f"cannot load canonical profile schema: {exc}") from exc
    Draft202012Validator.check_schema(schema)
    Draft202012Validator.check_schema(capability_schema)

    if not profile_path.exists():
        if require_profile:
            raise ContractError("production profile is required but docs/white-label/brand-profile.json is not published")
        if capability_profile_path.exists():
            raise ContractError("Android capability profile cannot be published without its canonical brand profile")
        return "brand and Android capability schemas valid; production profiles and brand archives are not yet published"

    try:
        profile = json.loads(profile_path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise ContractError(f"production profile is not valid JSON: {exc}") from exc
    errors = sorted(Draft202012Validator(schema).iter_errors(profile), key=lambda error: list(map(str, error.path)))
    if errors:
        details = "; ".join(
            f"{'/'.join(map(str, error.absolute_path)) or '<root>'}: {error.message}"
            for error in errors
        )
        raise ContractError("production profile does not satisfy the canonical schema: " + details)

    try:
        capability_profile = json.loads(capability_profile_path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise ContractError(f"Android capability profile is missing or invalid JSON: {exc}") from exc
    capability_errors = sorted(
        Draft202012Validator(capability_schema).iter_errors(capability_profile),
        key=lambda error: list(map(str, error.path)),
    )
    if capability_errors:
        details = "; ".join(
            f"{'/'.join(map(str, error.absolute_path)) or '<root>'}: {error.message}"
            for error in capability_errors
        )
        raise ContractError("Android capability profile does not satisfy its canonical schema: " + details)
    if capability_profile["brandProfileRevision"] != profile["profileRevision"]:
        raise ContractError("Android capability profile revision does not match the canonical brand profile revision")

    for platform, path_field, resource_field in (
        ("android", "archivePath", "resourceDirectory"),
        ("ios", "archivePath", "assetCatalogPath"),
    ):
        asset = profile["assets"][platform]
        relative = _safe_archive_path(asset[path_field])
        archive_path = root.joinpath(*relative.parts)
        try:
            archive_path.resolve(strict=True).relative_to(root.resolve(strict=True))
        except (OSError, ValueError) as exc:
            raise ContractError(f"{platform} archive path escapes the repository or does not exist: {relative}") from exc
        names = _validate_zip(archive_path, asset["sha256"])
        _inside_archive(names, asset[resource_field])
        if platform == "android":
            _validate_android_assets(archive_path, names, asset[resource_field])
        else:
            _validate_ios_assets(archive_path, names, asset[resource_field])

    return "brand profile and Android capability schemas, matching revisions, immutable archive digests, safe ZIP contents and platform icon requirements validated"


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument("--require-profile", action="store_true")
    args = parser.parse_args()
    try:
        print(validate_contract(args.root.resolve(), args.require_profile))
    except ContractError as exc:
        print(f"white-label contract validation failed: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
