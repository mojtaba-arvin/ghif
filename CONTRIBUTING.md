# Contributing to Ghif

## Branches

Create or reuse a relevant GitHub Issue before creating a human task branch. Use the exact format documented in the [branch naming policy](docs/governance/branch-naming.md), for example:

```text
feat/issue-123-add-recording-ingestion
fix/issue-124-preserve-upload-checksum
docs/issue-125-update-api-contract
```

Validate before pushing:

```sh
python3 scripts/check_branch_name.py feat/issue-123-add-recording-ingestion
```

## Commit messages and pull requests

Follow the [commit message policy](docs/governance/commit-messages.md) for every commit subject and PR title. Configure the repository's local hook as described there. Pull-request CI validates branch names, PR titles, and commit subjects.

## Changes

Keep pull requests focused, explain the user-visible or operational impact, link the tracking Issue, and include exact test/verification results. Do not claim unrun tests or bypass required checks.

## Go backend development

Requires Go 1.24 or newer. Run the API with:

```sh
go run ./cmd/ghif
```

Run the complete Go checks before opening a PR:

```sh
make check
```

The pull-request workflow also runs `go test -race ./...` and `go vet ./...`. Do not add credentials or secret values to repository files, test output, or logs.
