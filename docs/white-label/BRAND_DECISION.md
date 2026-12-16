# Ghif product identity

**Decision date:** 2026-12-16  
**Decision owner:** Product implementation (delegated by product owner)  
**Brand ID:** `ghif`

## Identity

- **Display name:** Ghif
- **Positioning:** A privacy-first recording and media-management companion with owner control and self-hosting support.
- **Tagline:** *Your recordings. Your control.*
- **Primary:** `#142B3A` (deep slate navy)
- **On primary:** `#FFFFFF`
- **Secondary:** `#27C7A5` (mint teal)
- **Mark:** A geometric letter G incorporating a restrained three-bar audio waveform. The mark deliberately avoids handset imagery and any implication of universal/native-SIM call capture.

## Platform namespace proposal

- Android application ID: `com.mojtabaarvin.ghif`
- iOS bundle identifier: `com.mojtabaarvin.ghif`
- iOS App Group: `group.com.mojtabaarvin.ghif`
- iOS Keychain service: `com.mojtabaarvin.ghif`
- iOS background upload session: `com.mojtabaarvin.ghif.background-upload`
- iOS Share Extension: `com.mojtabaarvin.ghif.share`

These are the selected candidate identifiers for the build profile. Their registration/availability and entitlement compatibility must be checked in the actual Apple Developer and Google Play accounts before store submission. This repository does not claim that either namespace has been registered. Signing identities, keystores, Apple team IDs and store credentials remain operator-owned and must never be committed.

## Capability defaults

Identity/device, telemetry, push and Remote Vault are all disabled in the initial profile. They remain independently configurable and must never gate standalone offline recording, playback, export or deletion. Production API endpoints and client IDs are omitted until an operator configures them.

## Asset production

The reviewed source mark is `assets/brand/ghif-mark.svg`. The deterministic generator at `scripts/generate_white_label_assets.py` creates the Android launcher resources, iOS 1024px app icon, reproducible platform ZIP archives, exact-byte SHA-256 digests and canonical `docs/white-label/brand-profile.json`. Generated archives and profile are published together from one commit by the dedicated asset-generation workflow. CI fixtures are not promoted to production assets.

## Release boundary

This identity decision authorizes design and candidate build identifiers; it does not assert identifier registration, signing readiness, store approval, carrier/OEM capability or native SIM two-way recording support.
