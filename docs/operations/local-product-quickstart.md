# Local product quickstart: GHif + VoxPipe

This guide starts the integrated local backend product. GHif owns the user-facing product API and recording/result lifecycle; VoxPipe is the separate audio-processing engine. Android and iOS are native clients, not Compose services.

## Required checkout layout

The product Compose file builds both repositories from sibling checkouts:

```text
workspace/
  ghif/
  voxpipe/
  android-sim-call-recorder/   # optional for Android native runs
  ios-sim-call-recorder/       # optional for iOS native runs
```

The backend directories must be siblings named `ghif` and `voxpipe`. Run commands from `workspace/ghif`.

## Prerequisites

- Docker Engine or Docker Desktop with Compose v2.24.4+ (the topology uses Compose merge tags).
- Python 3.11+ and Git.
- Outbound network access for first image pulls/builds and the one-time public model-cache initialization.
- Enough local CPU, memory and disk for PostgreSQL, MinIO, Docker images and CPU int8 Faster-Whisper inference.

No host Go, Android SDK or Xcode is required to start and exercise the backend. Those toolchains are needed only for native-client builds.

## Start the product

```sh
python3 scripts/product_dev.py up
python3 scripts/product_dev.py status
```

The command creates `.env.product.local` with mode `0600` if it does not exist, builds and starts the integrated topology, waits for GHif readiness and provisions a disposable GHif account/device. It generates independent local database credentials, GHif auth secrets and VoxPipe service credentials. These are local-only ephemeral values; do not copy them into a hosted environment or repository.

The product stack starts GHif API/worker, GHif PostgreSQL/MinIO, VoxPipe API/ingestion worker, VoxPipe model initialization and workflow worker, plus VoxPipe's independent PostgreSQL database and model-cache volume. Only the GHif API is published to host loopback `127.0.0.1:8080`. VoxPipe APIs, databases and internal services are not host-published in the normal stack.

The local OTP sink is private to the GHif API container and uses tmpfs. The reserved fictitious test number is `+12025550123`. No real SMS is sent.

## Run the real local end-to-end flow

```sh
python3 scripts/product_dev.py e2e
```

This is not a fake-provider unit test. It sends a generated synthetic speech WAV through GHif's authenticated recording API and worker, calls the real local VoxPipe Consumer API and runs the pinned local Faster-Whisper model. GHif then exposes the persisted transcript through its own processing-result API.

The E2E checks upload bytes and checksums, repeated upload/finalize idempotency, ambiguous-response recovery, bounded retries, GHif/VoxPipe worker restart recovery, tenant/account isolation and local deletion/erasure behavior. It also checks that a lost create response does not create duplicate VoxPipe work. It uses disposable local services and identities, not a hosted transcription provider, paid inference, real SMS or Remote Vault.

## Operator commands

| Command | Behavior |
|---|---|
| `python3 scripts/product_dev.py up` | Build/start stack and provision initial disposable account/device. |
| `python3 scripts/product_dev.py status` | Show Compose service health/state. |
| `python3 scripts/product_dev.py logs` | Show bounded logs with credential-like values redacted. |
| `python3 scripts/product_dev.py identity` | Provision another disposable local identity. |
| `python3 scripts/product_dev.py e2e` | Run the real GHif → VoxPipe → GHif result flow. |
| `python3 scripts/product_dev.py mobile` | Print native-client API origins and launch commands. |
| `python3 scripts/product_dev.py down` | Stop services but preserve volumes and local environment file. |
| `python3 scripts/product_dev.py reset` | Destructively remove this stack's containers, volumes and local secrets. |

`reset` permanently deletes disposable databases, media objects, model cache and local credentials. It does not target standalone Compose projects or hosted environments.

## Read the local OTP for native app login

The bootstrap does not print the OTP, access token or service credential. Read the one-time code only when signing in:

```sh
otp_dir="$(mktemp -d)"
chmod 700 "$otp_dir"
docker compose --env-file .env.product.local -f compose.product.yaml cp ghif-api:/run/ghif-dev/otp.json "$otp_dir/otp.json"
python3 -c 'import json,os,sys; print(json.load(open(sys.argv[1], encoding="utf-8"))["code"]); os.remove(sys.argv[1]); os.rmdir(os.path.dirname(sys.argv[1]))' "$otp_dir/otp.json"
```

Treat the OTP as a credential. Do not copy it into source files, issue comments, screenshots or CI artifacts.

## Native mobile clients

Keep the backend running. Both native clients communicate only with GHif's versioned Mobile Client API; neither app receives the VoxPipe URL, tenant ID, service token or internal workflow schema.

- Android Emulator API origin: `http://10.0.2.2:8080`. From the Android checkout run `./gradlew :app:installGhifLocalDebug`.
- iOS Simulator API origin: `http://127.0.0.1:8080`. From the iOS checkout run `SIMULATOR_NAME="iPhone 16" bash scripts/ios/run_ghif_local_simulator.sh`.

These commands build/install or launch native debug apps; they do not by themselves establish complete native upload/transcript/restart acceptance. Keep the downstream native acceptance status in [GHif roadmap](../ROADMAP.md) and the owning mobile repository. Physical devices are not exposed by the default loopback-only stack.

## Published GHif image mode (optional)

When a host cannot build GHif locally, supply both immutable GHif image digests; do not use moving tags:

```sh
GHIF_API_IMAGE='ghcr.io/mojtaba-arvin/ghif-api@sha256:<api-digest>' \
GHIF_WORKER_IMAGE='ghcr.io/mojtaba-arvin/ghif-worker@sha256:<worker-digest>' \
python3 scripts/product_dev.py up
```

The script validates that both digests are present and immutable. VoxPipe is still built from the sibling source checkout. Use image digests matching the GHif source expected by the consumer and retain their publication evidence.

## Troubleshooting

- API not ready: run `python3 scripts/product_dev.py status`, then `python3 scripts/product_dev.py logs`; check that host port 8080 is free.
- Model initialization in progress: inspect logs and wait for `voxpipe-model-init` and `voxpipe-workflow-worker` health. The first run downloads the pinned public model; later restarts reuse the model-cache volume.
- Transcript pending: check both `ghif-worker` and `voxpipe-workflow-worker`; the API does not run inference inline.
- Stale local credentials or tenant mapping: run `python3 scripts/product_dev.py reset` and then `up` to recreate a disposable environment.
- Contract mismatch: use [GHif Mobile API OpenAPI](../contracts/MOBILE_CLIENT_API_V1.yaml) for mobile-facing calls and the [processing worker integration boundary](../design/PROCESSING_WORKER_IMPLEMENTATION.md) for VoxPipe. Mobile clients must not call VoxPipe directly.

This guide describes a local development product, not a production deployment, real SMS integration, external-provider acceptance, App Store/Play Store publication or physical-device certification.
