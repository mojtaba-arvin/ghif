# Local product quickstart: GHif + VoxPipe

This guide starts the integrated local backend product. GHif remains the product owner; VoxPipe remains the independent audio-processing engine. Android and iOS are native clients and are never Compose services.

## Required checkout layout

The product Compose file builds both repositories from sibling checkouts:

```text
workspace/
  ghif/
  voxpipe/
  android-sim-call-recorder/   # optional for Android native runs
  ios-sim-call-recorder/       # optional for iOS native runs
```

The two backend directories must be siblings named `ghif` and `voxpipe`. Run the commands below from `workspace/ghif`.

## Prerequisites

- Docker Engine or Docker Desktop with the Compose plugin (Compose v2.24.4 or newer; the topology uses Compose merge tags).
- Python 3.11 or newer.
- Git and outbound network access for the first image build and the one-time public model-cache initialization.
- Enough local CPU, memory and disk for PostgreSQL, MinIO, Docker images and CPU int8 Faster-Whisper inference. The model is the public MIT `Systran/faster-whisper-tiny` revision pinned by VoxPipe; consult [VoxPipe's local speech workflow requirements](https://github.com/mojtaba-arvin/voxpipe/blob/main/docs/operations/local-speech-workflow.md).

No Go, Android SDK or Xcode installation is needed to start the backend. Those toolchains are required only for native client runs.

## Start the backend product

From `workspace/ghif`:

```sh
python3 scripts/product_dev.py up
```

The command creates `.env.product.local` with file mode `0600` if it does not exist, builds and starts the integrated Compose topology, waits for GHif readiness and provisions one disposable GHif account/device. It generates random local database credentials, authentication keys, a short-lived primary service token with `ingestion:read`, `ingestion:write`, `ingestion:erase` and `transcript:result:read`, plus a separate read-only token mapped to a second disposable VoxPipe tenant. The second token is used only to prove cross-tenant denial in E2E; it is never passed to GHif. The extra erasure grant exists only on the disposable local primary identity. Production OIDC scope changes remain operator-managed through `GHIF_VOXPIPE_OIDC_SCOPE`; if `ingestion:erase` is absent, GHif fails closed and keeps the recording in `deletion_pending`. VoxPipe receives only token digests and explicit, distinct tenant mappings; neither VoxPipe tenant UUID is derived from the GHif account UUID.

The OTP delivery sink is local-only and mounted in a size-limited tmpfs. The command prints account/device/tenant identifiers but never prints the OTP, access token or service credential. The reserved local test number is `+12025550123`.

The product stack starts GHif API/worker, GHif PostgreSQL/MinIO, VoxPipe API/ingestion worker, VoxPipe model initialization and the separately supervised VoxPipe workflow worker, plus VoxPipe's independent PostgreSQL database and model-cache volume. Only the GHif user-facing API is published to the host, on loopback `127.0.0.1:8080`. VoxPipe APIs, databases and internal services are not host-published in the normal stack. The E2E command temporarily applies `compose.product.e2e.yaml`, which publishes VoxPipe only on `127.0.0.1:18081` and routes the GHif worker through an E2E-only fault proxy. The proxy forwards to the real VoxPipe API, drops the first successful create response after VoxPipe persists it, then returns one retryable `503` before forwarding the idempotent retry. It is not a fake provider. The command removes the proxy and restores the default private topology after the test.

Read the current local OTP only when signing in, by copying the tmpfs file from the distroless API container into a private temporary directory:

```sh
otp_dir="$(mktemp -d)"
chmod 700 "$otp_dir"
docker compose --env-file .env.product.local -f compose.product.yaml cp ghif-api:/run/ghif-dev/otp.json "$otp_dir/otp.json"
python3 -c 'import json,os,sys; print(json.load(open(sys.argv[1], encoding="utf-8"))["code"]); os.remove(sys.argv[1]); os.rmdir(os.path.dirname(sys.argv[1]))' "$otp_dir/otp.json"
```

The command prints the one-time code to the local terminal and removes the temporary copy. Treat the code as a local credential; do not copy it into source files, issue comments, screenshots or CI artifacts.

## Operator commands

Run these from `workspace/ghif`:

| Command | Behavior |
|---|---|
| `python3 scripts/product_dev.py up` | Build/start the stack and provision the initial disposable account/device. |
| `python3 scripts/product_dev.py status` | Show service/container health and state. |
| `python3 scripts/product_dev.py logs` | Show the last 100 lines of service logs with credential-like values redacted. |
| `python3 scripts/product_dev.py identity` | Provision another disposable local account/device without printing its token. |
| `python3 scripts/product_dev.py e2e` | Run the real local GHif → VoxPipe → GHif result E2E. |
| `python3 scripts/product_dev.py mobile` | Print native Android Emulator/iOS Simulator API routes and launch commands. |
| `python3 scripts/product_dev.py down` | Stop services while preserving local volumes and the private local environment file. |
| `python3 scripts/product_dev.py reset` | Destructively remove this product stack's containers, volumes and local environment file. |

`reset` permanently deletes the disposable GHif/VoxPipe databases, media objects, model cache and local credentials. It does not target standalone Compose projects or any hosted environment.

## Real local VoxPipe end-to-end test

Run:

```sh
python3 scripts/product_dev.py e2e
```

This is not the deterministic fake-provider test suite. It starts from a generated synthetic speech WAV, sends the audio through GHif's authenticated recording API and worker, calls the real local VoxPipe Consumer API v1, and waits for the real local Faster-Whisper model to produce a transcript. GHif then projects that transcript through its own processing-result API.

The E2E scenario verifies source-byte integrity, duplicate upload/finalize idempotency, retry behavior, GHif and VoxPipe API/worker restart recovery, durable scheduling and real non-empty transcript output. It proves GHif cross-account read/delete denial and calls the real VoxPipe Consumer API with two distinct tenant credentials: the primary tenant can read its own session result and erasure receipt, while the second tenant receives `404` for both. The fault proxy proves the first real create response was lost after persistence, the retryable `503` was recovered, the GHif processing job stayed within its configured attempt bound, and the same idempotency key produced exactly one VoxPipe session and workflow. It also verifies deletion completion only after GHif media cleanup and VoxPipe local erasure, inspects the tenant-scoped erasure receipt and confirms active audio assets and workflow rows are gone. External-provider and backup-retention states remain separate and are not claimed deleted. It uses only disposable local identities and local model execution; it does not call a hosted transcription provider, use paid inference or require Remote Vault.

The test deliberately distinguishes:
- deterministic fake-provider tests (unit/contract coverage);
- this real local VoxPipe product path (actual HTTP API, PostgreSQL, model and transcript);
- credentialed external-provider acceptance in [GHif #91](https://github.com/mojtaba-arvin/ghif/issues/91), which remains independent and is not required for local development.

## Run the native mobile clients

Keep the backend running. Mobile clients communicate only with GHif's versioned Mobile Client API; neither app knows the VoxPipe address, tenant ID, token or internal workflow schema.

### Android Emulator

From `workspace/android-sim-call-recorder`:

```sh
./gradlew :app:installGhifLocalDebug
```

The debug-only `GhifLocal` flavor uses `http://10.0.2.2:8080`, the Android Emulator host-gateway address. It has a clearly local app identity and does not use production branding or signing inputs. Open the installed Ghif Local app, sign in with the reserved test number and current local OTP, import a WAV from the emulator's Downloads/Files picker, and wait for the GHif processing result view.

### iOS Simulator

From `workspace/ios-sim-call-recorder`:

```sh
SIMULATOR_NAME="iPhone 16" bash scripts/ios/run_ghif_local_simulator.sh
```

The native runner checks that the GHif API is ready at `http://127.0.0.1:8080`, builds the Ghif app and Share Extension with local-only test identifiers, boots the selected iOS Simulator and launches the app. Sign in with the same reserved test number/current OTP, import a WAV through the app's document/import flow, and wait for the Ghif-owned transcript result.

To create a small synthetic speech WAV for manual native import, use the already-built VoxPipe workflow-worker image (from `workspace/ghif`):

```sh
docker compose --env-file .env.product.local -f compose.product.yaml run --rm --no-deps --entrypoint espeak-ng voxpipe-workflow-worker --stdout "This is a local Ghif recording integration test." > /tmp/ghif-local-sample.wav
```

On Android Emulator, copy it into Downloads with:

```sh
adb push /tmp/ghif-local-sample.wav /sdcard/Download/ghif-local-sample.wav
```

On iOS Simulator, place the same WAV in the simulator's Files app (On My iPhone) using the Simulator's file-sharing/drag-and-drop workflow, then select it from the Ghif import picker. The local speech model produces the transcript; no fixture transcript is injected into the app.

The native launch commands are real simulator/emulator builds and launches, but they do not by themselves prove the complete live upload/result journey. Keep Android #243 and iOS #248 open until a native app run against this exact local backend stack uploads the WAV and displays the actual transcript, with restart/resume evidence.

## Host routing and physical devices

The default backend bind is intentionally loopback-only:

- Android Emulator: `http://10.0.2.2:8080` maps to the host's loopback-published GHif API.
- iOS Simulator: `http://127.0.0.1:8080` reaches the host GHif API directly.
- Physical devices are not exposed by the default stack. Do not change the bind to `0.0.0.0` or commit a LAN address. If physical-device testing is explicitly needed, place a trusted HTTPS development proxy on the selected host LAN interface, firewall it to the test device, and supply that HTTPS origin through the existing build-time/runtime API configuration (`ghifApiBaseUrl` for Android or `GHIF_API_BASE_URL` for iOS). Do not hard-code device/host addresses in app source and do not send local bearer tokens to the device.

The default native runner intentionally supports Emulator/Simulator loopback only. Production app configuration must use an owner-controlled HTTPS endpoint and a public client identifier; it must never embed a service credential.

## Data ownership and optional services

- GHif owns end-user accounts, devices, original recordings, processing lifecycle and user-visible transcript projections.
- VoxPipe owns its independent ingestion, workflow, transcript and model-runtime data.
- GHif and VoxPipe PostgreSQL databases, credentials, networks, object/staging volumes and model-cache volume remain independent.
- Remote Vault is not started and is not a prerequisite for the core recording/transcription path.
- Push/APNs, telemetry activation and credentialed external providers are independent optional capabilities.

## Troubleshooting

- **GHif API is not ready:** run `python3 scripts/product_dev.py status`, then `python3 scripts/product_dev.py logs`. Check that port 8080 is not already occupied; the local API binds to `127.0.0.1:8080`.
- **Model initialization is still running:** inspect the logs and wait for `voxpipe-model-init` and `voxpipe-workflow-worker` health. The first run downloads the pinned public model; later restarts reuse the separate model-cache volume.
- **Transcript remains pending:** verify `voxpipe-workflow-worker` and GHif `ghif-worker` are healthy, then inspect sanitized logs. The API does not run inference inline.
- **Credentials or tenant mapping are stale:** run `python3 scripts/product_dev.py reset` and then `up` to generate a fresh disposable environment. Reset destroys only this named product stack.
- **Contract or route mismatch:** use the pinned [VoxPipe Consumer API v1.5.0 integration contract](https://github.com/mojtaba-arvin/ghif/blob/main/docs/design/PROCESSING_WORKER_IMPLEMENTATION.md) and GHif's [Mobile Client API v1.0.0](https://github.com/mojtaba-arvin/ghif/blob/main/docs/contracts/MOBILE_CLIENT_API_V1.yaml). Mobile clients must not call VoxPipe directly.

This guide describes a local development product, not a production deployment, external provider acceptance, App Store/Play Store publication or physical-device certification.
