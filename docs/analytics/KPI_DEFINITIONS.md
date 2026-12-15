# Mobile telemetry KPI definitions (stable v1 candidate)

Status: Draft stable-v1 `1.0.0` candidate for issue #175. These definitions are intentionally conservative: each metric names its source and what it cannot prove. Android's bounded queue/authenticated sender (PR #280) and iOS's bounded queue/authenticated sender (PR #281) are merged with draft-contract consumer tests passing; promotion remains gated on Android consent/account lifecycle, iOS exact-version consumer conformance and deployment configuration validation. This does not imply production activation, store installs or APNs/FCM delivery.

## Event and identity rules

- A mobile event is scoped to the authenticated Ghif account and the active registered device bound to the bearer token. Clients never send `user_id` or `device_id`.
- `event_id` is the idempotency key. A byte-equivalent replay is counted once; reuse with a changed payload is a conflict.
- Recording lifecycle events share a random `operation_id` generated per capture attempt. It is a correlation key only (not a recording/media ID), is never grouped or returned as a KPI dimension, and expires with raw event retention.
- `sequence` is monotonic per registered device/installation and capped at the JavaScript safe-integer maximum. Network delivery may be out of order; the server does not reject a valid delayed event merely because a higher sequence arrived first.
- Only the five allowlisted event types and their typed properties in `MOBILE_TELEMETRY_EVENT_V1.schema.json` are dimensions. No free-form property bag, raw identifiers or content is accepted.
- Client event timestamps are observations, not trusted server time. Received time is authoritative for ingestion and retention; occurred time is used only for cohort/activity analysis within the accepted skew window.

## KPI catalogue

| KPI | Formula | Authoritative source | Blind spots |
|---|---|---|---|
| Store-reported installs | Count from the selected App Store / Play Store reporting export, by store and reporting period | External store reports | Not available from Ghif telemetry; store attribution and re-installs follow each store's definitions |
| Telemetry-observed activation | Distinct accounts whose first accepted `app_opened` event occurs in the period | Accepted mobile telemetry, account/device derived from access token | Not an install count; users who never grant network access or never open after login are not observed |
| Active devices (30d) | Distinct active registered devices with at least one accepted `app_opened` in the trailing 30 days | Accepted mobile telemetry and registered-device ownership | Does not prove a human actively used the app; multiple devices per account count separately |
| Recording attempts | Count of distinct `operation_id` values on accepted `recording_started` events | Accepted mobile telemetry | Client-reported; offline queue expiry or disabled telemetry can undercount |
| Local recordings saved | Count of distinct `operation_id` values with a matching accepted `recording_started` and `recording_saved` event | Accepted mobile telemetry | Client-reported local save only; not proof of upload, server persistence, complete call capture or playback |
| Recording failure rate | Distinct started `operation_id` values with a terminal `recording_failed` event divided by distinct started `operation_id` values with either terminal `recording_saved` or `recording_failed`, grouped by the start-event cohort and reported only after a 7-day observation window | Accepted mobile telemetry | Client-reported and subject to event loss; incomplete attempts remain unknown; do not compare with server upload failure rate |
| Server upload success rate | Upload sessions with server status `completed` divided by all upload sessions created in the period, evaluated at report `as_of` | Ghif `upload_sessions` lifecycle table | Open/finalizing sessions remain in the denominator until completed; only active accounts are included. Platform comes from the registered device; app version is not recorded by this server source. Must not be calculated from `recording_saved` or client-reported upload events |
| Push permission granted | Distinct active devices whose latest accepted `push_permission_changed` state is `granted` | Client permission event | Not proof that an APNs/FCM token is registered or that a notification was delivered |
| Push delivery success | Provider-acknowledged deliveries divided by provider-submitted deliveries | APNs/FCM provider receipts | Unavailable until provider receipts are integrated; permission events are not a substitute |

## Retention cohorts

The cohort key is the account's first accepted `app_opened` timestamp, using the server-received timestamp to avoid trusting arbitrary client clocks. An account is active in a retention window if any owned active device emits an accepted `app_opened` event in that window.

- D1: activity in `[activation + 24h, activation + 48h)`.
- D7: activity in `[activation + 168h, activation + 192h)`.
- D30: activity in `[activation + 720h, activation + 744h)`.
- Denominator includes only accounts whose full observation window has elapsed by the report's `as_of` time. This avoids right-censoring recent cohorts.
- Retention rate is active cohort accounts divided by eligible cohort accounts. Report numerator, denominator, cohort date and `as_of` time.

## Retention and deletion

- Raw event rows are retained for 90 days from server receipt.
- Per-account daily KPI contribution rows are retained for 400 days. They contain only app-open and recording-cohort timestamps plus the latest push-permission state; event IDs and operation IDs are not copied into these rows.
- Recording `operation_id` correlation state is retained for 90 days, matching raw-event retention, then deleted. Daily recording contribution timestamps remain for the 400-day KPI window.
- One minimal first-accepted activation watermark per account is retained until account deletion so an account returning after 400 days is not misclassified as a first activation.
- KPI values are calculated from account-linked contribution rows; do not maintain irreversible global counters that cannot be corrected after deletion.
- Account deletion immediately removes raw event rows, operation correlations, activation watermark and contribution rows for that account. Subsequent aggregate queries must reflect that deletion.
- Store-reported installs remain in a separately sourced external report and must not be joined to user-level Ghif events.

## Aggregate reporting API

The candidate reporting endpoint is `GET /v1/telemetry/kpis`. It is available only when `GHIF_MOBILE_TELEMETRY_ENABLED=true` and uses a separate operator-provisioned `GHIF_TELEMETRY_OPERATOR_KEY` (32-byte high-entropy base64url secret), never a mobile-user access token. The key is compared in constant time and is never logged or returned.

- Required `from` and `to` timestamps define a maximum 400-day window.
- Optional `group_by` accepts only `date`, `platform` and `app_version`.
- Responses carry metric, source, unit, value, observation window and `as_of`; ratio metrics also carry numerator and denominator.
- For `unit: ratio`, `denominator` MUST be greater than zero, `numerator` MUST NOT exceed `denominator`, and `value` MUST equal `numerator / denominator` within `1e-6`; omit a ratio with no eligible denominator rather than reporting zero.
- No account-level/device-level dimensions or user-level event export are exposed. A requested dimension unavailable from a metric's authoritative source is omitted from that result (for example, server upload outcomes have no app-version field).
- A metric whose authoritative external/provider source is not configured is omitted, not substituted with zero.

## Reporting constraints

- The initial aggregate API may group only by date, platform, app version and the KPI names above.
- Do not expose phone number, contact identity, recording ID, file name, transcript, audio metadata, signed URL, raw IP, user-agent or arbitrary client property as a dimension.
- Counts should include source labels (client-reported, Ghif-server-observed or external-store-reported) and the observation window.
- Empty or missing telemetry is `unknown / not observed`, never zero installs or zero recordings by inference.
