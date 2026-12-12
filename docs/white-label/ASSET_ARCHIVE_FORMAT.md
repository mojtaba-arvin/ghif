# Ghif mobile brand asset archive format

**Contract:** `ghif.brand-profile/v1`

This document defines the bytes covered by each `assets.*.sha256` value and the safe extraction contract shared by Android and iOS consumers.

## Archive identity

- Each platform asset bundle is one ZIP archive stored in the Ghif repository.
- `assets.android.archivePath` and `assets.ios.archivePath` are repository-relative paths to those archives.
- The profile and both archives must be read from the same immutable Git commit SHA. Consumers must resolve the raw archive URL using that exact commit, never a moving branch or tag.
- `assets.*.sha256` is SHA-256 over the exact ZIP file bytes as downloaded, before extraction, represented as 64 lowercase hexadecimal characters.
- The digest does not cover extracted files, a directory tree, or a reconstructed archive.
- Any byte change requires a new digest, archive path and profile revision.

## ZIP creation requirements

For reproducible archives, publishers must:
- Include only the platform's distributable brand resources; no signing keys, credentials, generated build outputs or unrelated source.
- Use UTF-8 POSIX relative paths with `/` separators.
- Sort entries by their UTF-8 path bytes in ascending order.
- Use a fixed ZIP timestamp of 1980-01-01 00:00:00 UTC for every entry.
- Use regular files and directories only; symlinks and special files are forbidden.
- Use fixed Unix permissions: 0644 for files and 0755 for directories.
- Use DEFLATE compression at level 9 for files; directory entries may be omitted.
- Omit archive comments, per-entry comments and nonessential extra fields.
- Avoid duplicate paths, including duplicates that become equal after path normalization.

The SHA-256 remains the authority for integrity even when an archive is reproducibly generated.

## Consumer verification and extraction

Before packaging:
1. Resolve the archive path against the exact profile Git commit.
2. Download the ZIP as raw bytes and calculate SHA-256.
3. Compare the digest using constant-time comparison where available; fail closed on mismatch.
4. Inspect the archive before extraction. Reject absolute paths, drive-qualified paths, backslashes, empty or dot segments, any `..` segment, duplicate normalized paths, symlinks, encrypted entries and unsupported compression methods.
5. Enforce implementation-defined conservative maximum compressed and expanded sizes and maximum entry counts.
6. Extract only beneath a newly created, empty destination directory. Resolve every destination and verify it remains beneath that directory.
7. Resolve `resourceDirectory` (Android) or `assetCatalogPath` (iOS) relative to the extracted archive root and validate the platform-specific required resources before packaging.

Never fall back to a previously cached archive when verification fails. Cache only by immutable Git commit plus archive path plus digest.

## Platform payload requirements

- Android archives must contain the adaptive launcher foreground/background resources and density-specific legacy launcher fallback required by the Android build.
- iOS archives must contain the complete app icon asset catalog and the required universal 1024×1024 opaque PNG.
- CI fixtures may use synthetic identifiers, colors and neutral icons. They are test-only and must never be published as a production profile or brand archive.
