# Remote Vault receipt-key operations

This runbook applies only when the optional Remote Vault adapter is enabled. It covers the dedicated receipt HMAC keyring configured with `GHIF_REMOTE_VAULT_RECEIPT_ACTIVE_KEY_ID` and `GHIF_REMOTE_VAULT_RECEIPT_KEYS`.

It is an operator procedure, not evidence that production key custody, a configured alert destination or an incident drill has occurred. The deployment owner must record the actual secret-manager, approvers, deployment identifiers and timestamps in the organization's private operational system. Never put key material, encoded keys, raw receipts, bearer tokens or customer identifiers in GitHub issues, pull requests, logs or this runbook.

## Safety invariants

- Keep the receipt key separate from access-token, refresh-token, OTP, cursor, tombstone and provider keys.
- Use cryptographically random keys with at least 32 decoded bytes. Keep key material in the deployment's approved secret manager; only non-secret key IDs belong in configuration records.
- Configure exactly one active key and no more than three retained verification-only keys (four entries total).
- Every replica that serves the adapter must receive a consistent active key ID and verification keyring. Do not roll out a mixed keyring that causes replicas to disagree about which receipt keys are valid.
- Never remove a verification key while an unexpired receipt may still reference its key ID, unless the incident commander explicitly accepts the resulting recovery impact.
- Unknown or retired key IDs fail closed. There is no safe way to re-key an old digest because the raw receipt is not stored.
- Keep the adapter disabled unless the deployment has an approved key custody and recovery process.

## Planned key rotation

1. **Authorize and inventory.** Record the change ticket, approver, current active key ID, key IDs retained for verification, deployment revision and the maximum receipt validity/retention period. Do not export receipt digests or raw receipt values for this inventory.
2. **Generate the replacement.** Generate a new independent random key in the approved secret manager. Do not generate it in a shell history, CI log, repository, issue or pull request. Assign a new non-secret key ID.
3. **Prepare the overlap.** Set the new key ID as `GHIF_REMOTE_VAULT_RECEIPT_ACTIVE_KEY_ID`; include the new key and every still-required prior key in `GHIF_REMOTE_VAULT_RECEIPT_KEYS`. Keep the prior keys available for verification. Check the four-key bound before deployment.
4. **Deploy consistently.** Roll out the same immutable secret/configuration revision to every API replica. Follow the platform's readiness and rollback procedure. Do not route receipt creation to a replica with a different keyring.
5. **Verify issuance and verification.** Using synthetic disposable identities in a non-production environment, create a deletion receipt and confirm the stored metadata identifies the new key ID without exposing the receipt or key. Verify an existing synthetic receipt created under the prior key still works. Check that logs and security events contain no raw receipt, cursor, client IP or key material.
6. **Observe overlap.** Monitor receipt-status success/failure, unknown/retired-key errors, rate-limit signals and replica configuration consistency. Keep prior keys until all associated receipts have expired or have been explicitly invalidated through an approved recovery process.
7. **Retire deliberately.** Obtain a second approval, verify the receipt-retention inventory without extracting secret values, remove only the expired key from the keyring, and deploy the same revision to all replicas. Verify that new receipts still work and that an intentionally retired synthetic key fails closed.
8. **Close the change.** Record key IDs, secret-manager version references (not values), deployment revision, approvers, verification run IDs and retirement timestamp in the private operational record.

If the keyring would exceed four entries, stop. Do not remove a still-needed key to make room; first complete an approved receipt expiry/invalidation and recovery plan.

## Suspected or confirmed key compromise

1. **Declare and contain.** Open the organization's security incident, identify the potentially exposed key ID and secret-manager versions, restrict access to the affected secret, and stop any unauthorized distribution. Do not paste the key or suspected receipt into incident chat.
2. **Assess impact.** Determine whether the attacker could read, copy or use the key; identify the affected deployments and time window. Preserve relevant sanitized audit records. Treat the key as compromised if exposure cannot be ruled out.
3. **Choose the recovery boundary.** A compromised receipt key cannot be silently replaced while preserving verification of receipts bound to it: raw receipts are not stored and the old digest cannot be re-keyed. The incident commander must choose between (a) retaining the key temporarily while containing access, if continued receipt verification is safer, or (b) removing it immediately and accepting that receipts bound to it will fail closed and require the account-recovery path. Document the decision and customer-impact assessment.
4. **Rotate.** Generate a fresh key in the approved secret manager, make it active, and update the keyring on every replica. If the compromised key is removed, remove it from every replica in the same rollout. Do not reuse the compromised key or copy it into a new key ID.
5. **Validate.** Verify readiness and configuration consistency; use only synthetic receipts to confirm new issuance and the selected old-key behavior. Confirm unknown/retired key IDs fail closed. Do not test with a real user's receipt.
6. **Review persistence and exposure.** Review secret-manager access, deployment audit history, CI permissions, backups and any locations where configuration could have been copied. Rotate any other credential only if there is evidence it shared exposure; receipt keys must remain purpose-separated.
7. **Recover affected accounts.** Use the documented account-recovery process for receipts that can no longer be verified. Do not bypass authorization or manually mark provider erasure complete.
8. **Close the incident.** Record the key IDs affected, decision rationale, deployment/config revisions, recovery count, approvers and follow-up controls in the private incident system.

## External alert-delivery configuration

The optional signed webhook is configured only when the Remote Vault adapter is enabled. Set both variables on every API replica from the deployment's secret manager:

- `GHIF_REMOTE_VAULT_ALERT_WEBHOOK_URL`: an HTTPS endpoint controlled by the operator. Do not include URL credentials, query parameters or fragments.
- `GHIF_REMOTE_VAULT_ALERT_WEBHOOK_SECRET`: standard Base64 encoding of at least 32 cryptographically random bytes. Generate and store it outside the repository and CI.

Example shape (the value is illustrative, not a usable destination or secret):

```dotenv
GHIF_REMOTE_VAULT_API_ENABLED=true
GHIF_REMOTE_VAULT_ALERT_WEBHOOK_URL=https://alerts.example.org/integrations/ghif
GHIF_REMOTE_VAULT_ALERT_WEBHOOK_SECRET=<base64-encoded-random-secret>
```

The adapter remains disabled by default. Supplying either webhook variable without the other, configuring a non-HTTPS URL, or configuring the webhook while the adapter is disabled causes startup configuration validation to fail. The webhook secret is never logged or included in event payloads.

### Delivery contract

- Alert-level security events are written to a durable PostgreSQL outbox in the same transaction as the event. A committed event cannot be lost between recording and scheduling delivery.
- The API process runs a cancellable delivery worker when the webhook is configured. Workers claim rows with short leases and PostgreSQL `SKIP LOCKED`, so multiple replicas can deliver concurrently without claiming the same active lease.
- The worker sends a JSON payload containing only `event_id`, `occurred_at`, `request_id`, `event_type`, `outcome` and `abuse_signal`. It never sends account/user IDs, phone numbers, client IPs, raw receipts, cursor values, bearer tokens or key material.
- `X-Ghif-Signature` is `sha256=<hex>`, an HMAC-SHA-256 over the exact request body. The request also carries `X-Ghif-Event-ID` and `X-Ghif-Event-Timestamp`. Receivers must verify the signature in constant time and deduplicate by event ID.
- Any 2xx response acknowledges delivery. Transport failures and non-2xx responses are retried with bounded exponential delay (1, 2, 4, 8, then 15 minutes; capped at 15 minutes). Delivery is at-least-once: a receiver must be idempotent because a timeout can occur after it accepted an event but before Ghif received the response.
- Only a coarse error code (`transport_error`, `http_4xx`, `http_5xx` or `delivery_error`) is persisted. Response bodies and transport error strings are not stored or logged.
- Undelivered outbox rows and their event records are retained until delivery; delivered outbox rows are retained for 90 days. The ordinary security-event retention remains 30 days after delivery. Operators must monitor the pending outbox backlog and delivery-failure logs.
- The worker does not make the destination reachable or provision credentials. The deployment operator must configure an approved alert-management endpoint and verify delivery there.

### CI incident-drill evidence

The Go integration suite includes `TestRemoteVaultSecurityAlertDeliveryEndToEndIncidentDrill`. It uses a disposable PostgreSQL database and a loopback HTTP receiver permitted only by the webhook's local-test exception to exercise the durable outbox and delivery worker together. The receiver verifies the HMAC over the exact request body, checks the event ID/timestamp headers and sanitized payload, records the event, deliberately returns HTTP 503 after first receipt, then accepts the replay. The test verifies the retry preserves the event ID and signature, the receiver deduplicates the replay, and the outbox is acknowledged only after the 2xx response.

This CI rehearsal proves the GHif-owned delivery path and retry semantics. It does **not** prove that a production alert destination is configured/reachable, that the production signing secret is correctly held, that an operator received/responded to a real incident, or that a deployed edge proxy/load balancer redacts logs. Those remain separate production acceptance evidence.

### Monitoring and alert triage

The application records pseudonymous security events and structured log signals for:
- unusual global receipt-status polling volume;
- per-IP, per-network and global status/invalid-receipt limits;
- distributed invalid-receipt guessing;
- adaptive throttling;
- security-retention worker failures.

When delivery is enabled, alert-level events are also sent to the configured webhook. When delivery is not configured, they remain in the durable outbox and are not considered delivered. A stored event or log line alone is not proof of external notification.

For each event:
1. Correlate by event ID, request ID and event type only. Do not log or copy raw receipt values, cursor strings, bearer tokens, account IDs or client IP addresses into an incident.
2. Check whether the event is isolated or distributed across pseudonymous network buckets and whether adaptive blocks are escalating.
3. Confirm that the event/counter retention worker is healthy and the expected 30-day/24-hour retention policies are in force.
4. Inspect the outbox backlog and coarse failure codes; do not dump request bodies, secrets or receiver responses.
5. Preserve sanitized evidence and investigate upstream proxy behavior separately; application redaction does not prove edge-proxy/load-balancer redaction.
6. Escalate repeated distributed guessing, unexpected global-limit activity, key-ID failures or retention-worker errors under the organization's security incident process.

## Required drill evidence

Before claiming operational acceptance, run and record a controlled non-production drill that demonstrates:
- planned rotation with old/new overlap across every replica;
- successful verification of an old synthetic receipt during overlap;
- retirement of an expired synthetic key and fail-closed behavior afterward;
- emergency compromise decision, containment, rotation and recovery of a synthetic affected account;
- delivery of the relevant alert to the actual approved alert destination;
- log redaction at both application and deployed edge-proxy layers.

Record the exact source SHA, configuration revision, non-secret key IDs, workflow/run references, replica set, timestamps, approvers and observed outcomes. Never attach key material, real receipts, tokens or personal data.

## Explicit non-claims

This runbook does not establish production key custody, successful key rotation, compromise response, successful delivery to a deployment-owned alert destination, edge-proxy redaction, provider-side erasure, off-host backup expiry or stable Remote Vault v1 conformance. Those require deployment-owned evidence and independent review.
