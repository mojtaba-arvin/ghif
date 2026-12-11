# CI validation policy

## Operating principles

Pull requests are the single source of validation. Feature-branch push events do not run a second copy of the full policy workflow. The protected `main` ruleset continues to require the stable **Pull request policy gate** status check.

Every pull request always runs branch-name validation, PR-title and commit-message validation, the Python policy-validator unit suite, and the aggregate gate. Additional checks are selected from the complete changed-file set.

The path classifier is deliberately fail-closed: an empty diff, an unknown path, or a change to the classifier, aggregate gate, or workflow configuration selects full validation. Mixed changes select the union of all applicable checks.

## Path-to-validation matrix

| Changed paths | Documentation | Go tests | Compose E2E | Container validation |
|---|---:|---:|---:|---:|
| `docs/**`, `.agents/**`, Markdown, README, AGENTS, CONTRIBUTING | Yes | No | No | No |
| `scripts/**/*.py`, `tests/**/*.py` | Policy Python suite | No | No | No |
| Go source, `go.mod`, `go.sum` | If Markdown also changed | Yes | Yes | Yes |
| Dockerfile, Compose files, `.dockerignore` | If Markdown also changed | No | Yes | Yes |
| `.github/**`, CI classifier/gate and their tests | If Markdown also changed | Yes | Yes | Yes |
| Unknown runtime, policy, schema, migration, build or data paths | If Markdown also changed | Yes | Yes | Yes |

For a mixed change, the checks are combined. For example, a Markdown plus Go change runs documentation validation and all Go-dependent checks.

## Scenario behavior

- **Documentation-only:** fast policy checks plus `git diff --check`; no PostgreSQL, MinIO, race tests, Compose E2E, Docker builds, QEMU, or multi-architecture builds.
- **Python policy/tooling:** policy validator unit tests run in the always-on commit-message job. Workflow and CI-routing changes additionally select full validation.
- **Go source/dependency:** module graph, formatting, race-enabled Go tests, PostgreSQL/MinIO integration, backup/restore drill, `go vet`, Compose E2E, and container image validation.
- **Compose/Docker-only:** Compose E2E and container/Compose model validation; Go tests are skipped.
- **Workflow, classifier, gate, unknown, or mixed runtime changes:** full applicable validation.
- **Release:** `publish-containers.yml` remains independent and publishes only on its existing main/tag/manual conditions.
- **Agent task, template update, and real-provider preflight:** their existing dedicated workflows and triggers remain independent.

## Aggregate gate contract

The classifier job must succeed. Branch and commit policy checks must always succeed. Each selected validation job must succeed. A non-selected job may be `skipped` (or succeed if GitHub executes it); failure, cancellation, or skipping a selected job fails the aggregate gate. In particular, Compose E2E is explicitly checked and cannot be silently ignored.

## Performance measurement

Compare the GitHub Actions run and job durations before and after this policy using the same change class. The observed documentation-only baseline on 2026-12-11 ran Go tests (about 2m21s), Compose E2E (about 2m05s), and container validation (about 3m18s), in addition to a duplicate push run. The expected documentation-only path retains only short policy checks and a diff whitespace check; no fixed speedup is claimed until a post-change run confirms it.
