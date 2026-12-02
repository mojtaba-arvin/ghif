# Branch naming policy

**Status:** canonical policy for new human-authored branches.

## Required format

```regex
^(main|(feat|fix|test|docs|refactor|perf|ci|build|chore|audit|quality)/issue-[0-9]+-[a-z0-9]+(-[a-z0-9]+)*)$
```

The only human-authored exception is the default branch `main`. Allowed prefixes are exactly:

`feat`, `fix`, `test`, `docs`, `refactor`, `perf`, `ci`, `build`, `chore`, `audit`, `quality`.

Examples:

- `feat/issue-123-add-recording-ingestion`
- `fix/issue-124-preserve-upload-checksum`
- `docs/issue-125-update-api-contract`
- `chore/issue-126-refresh-ci-cache`

## Issue and slug requirements

- Create or reuse a real, relevant GitHub Issue in this repository before creating a human task branch.
- The issue number in the branch must identify that issue.
- Use a lowercase ASCII kebab-case slug that describes the work.
- Do not use agent names, session IDs, dates, usernames, or opaque identifiers in branch names.
- Do not use extra path segments, underscores, uppercase characters, or unsupported prefixes.

## Local validation

Run:

```sh
python3 scripts/check_branch_name.py chore/issue-126-refresh-ci-cache
```

The script exits zero for a valid name and non-zero with a diagnostic for an invalid name. The validator is the executable source of truth; tests live in `tests/test_branch_name.py`.

## Pull-request enforcement boundary

The `branch-name` job in `.github/workflows/pull-request.yml` validates the actual PR head ref on every PR open, synchronize, reopen, or edit event. This is a PR-time check: GitHub Actions runs after a branch and PR exist. It does not prevent arbitrary ref creation.

There is currently no bot-ref exception. If a GitHub-generated bot branch is introduced later, document and narrowly exempt only that authenticated bot in CI; never add bot prefixes to the human validator.

## Legacy transition

The policy applies prospectively to new human-authored branches. Existing refs are not silently renamed or deleted.

| Legacy branch | Head SHA | PR / state | Disposition |
|---|---|---|---|
| `docs/bootstrap-roadmap-2026-12` | `e04c95dbae1ed15f0b45ddb6e30a0150a2c01f67` | PR [#4](https://github.com/mojtaba-arvin/ghif/pull/4), merged | Preserve as a historical ref; do not rename or delete as part of this rollout |

At the baseline audit, `main` was the default branch at `63b93a14038d336486262f6ee33c72bfd5853783`; PR #4 was merged and no open PR head required migration. Re-inventory refs and PRs during future policy changes.

## Policy ownership

This document is the single normative source for branch names. Agent and contributor guidance must link here rather than maintain competing regexes. Changes require an explicit policy update, tests, and CI review.
