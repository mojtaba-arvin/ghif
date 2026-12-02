# Commit message policy

**Status:** canonical policy for new commits and pull-request titles.

## Header format

Use Conventional Commits:

```text
<type>(<optional-scope>)<optional-breaking-marker>: <summary>
```

Allowed types are exactly:

- `feat` — user-visible capability.
- `fix` — defect correction.
- `docs` — documentation and policy.
- `test` — tests and verification.
- `refactor` — behavior-preserving restructuring.
- `perf` — measured performance improvement.
- `ci` — CI and automation.
- `build` — build, dependency, packaging, and release infrastructure.
- `chore` — maintenance that does not fit a more specific type.
- `revert` — revert a prior change.

A scope is optional. When present, it must be lowercase kebab-case ASCII. The summary must be non-empty, lowercase, specific, action-oriented, and no longer than 100 characters including the complete header. Do not end it with a period or use vague progress-only text such as `updates`, `work`, `misc`, `fix stuff`, or `WIP`.

Examples:

```text
feat(ingestion): add resumable upload sessions
fix(storage): preserve committed object metadata
docs(governance): document branch naming rules
test(identity): cover expired OTP challenges
ci(workflows): validate every pull request commit
refactor(jobs): isolate retry scheduling
perf(ingestion): reduce bounded buffer allocations
build(deps): update Go toolchain
chore(git): configure repository commit hooks
revert(api): restore previous error response
```

## Breaking changes

Mark a breaking commit with `!` immediately before the colon and include a non-empty `BREAKING CHANGE:` footer after a blank line:

```text
feat(api)!: remove the legacy response field

BREAKING CHANGE: clients must use the replacement field
```

A PR title containing `!` must have a matching non-empty `BREAKING CHANGE:` paragraph in the PR description. The validator checks commit footers and the PR description separately.

## Local validation and hook

Validate one message:

```sh
python3 scripts/check_commit_message.py --message "feat(ingestion): add resumable upload sessions"
```

Install the repository hook for this clone:

```sh
git config core.hooksPath .githooks
```

The tracked `.githooks/commit-msg` hook checks every new local commit message. Hooks are developer feedback, not a security boundary: they can be bypassed with `--no-verify` or omitted by not installing them.

## Pull-request validation

The `commit-message` job in `.github/workflows/pull-request.yml` validates:

1. The PR title, because Ghif uses squash merges and the title becomes the resulting commit subject.
2. Every commit message in the PR, not only the head commit. The validator follows GitHub's pagination links until the terminal page and fails closed on API, pagination, missing-data, or validation errors.
3. The aggregate `policy-gate` depends on both branch-name and commit-message validation and fails if either does not succeed.

The workflow runs on PR open, synchronize, reopen, and edit events, so title edits are rechecked. It uses read-only repository/PR permissions and does not execute untrusted PR code. The scripts are checked out from the exact PR head; this is validation, not a trusted security control against malicious changes to the validator itself.

## Enforcement boundary and merge strategy

Ghif uses squash merging, so PR titles are validated as the resulting commit subject. PR CI validates after a PR exists; it does not prevent arbitrary ref creation. A local hook is advisory.

### Verified `main` ruleset state (2026-12-02)

The repository has an active ruleset named `protected main` (ID `28536595`) targeting `refs/heads/main`. It currently enforces only:

- `deletion`
- `non_fast_forward`

Its bypass actor list is empty and the connected user cannot bypass it. It does **not** currently contain a `required_status_checks` rule. The branch-protection endpoint returned 403, but the repository ruleset endpoint was readable. Therefore, the branch-name and commit-message CI checks are passing checks, but they are **not yet required at merge**.

Issue [#11](https://github.com/mojtaba-arvin/ghif/issues/11) tracks the remaining ruleset change. The exact check-run context is `Pull request policy gate`, produced by GitHub Actions integration ID `15368`. After the ruleset is updated, verify it with `gh api repos/mojtaba-arvin/ghif/rulesets/28536595`.

To preserve the existing protections and require the aggregate check, an administrator with repository Administration: write permission can run:

```sh
gh api --method PUT repos/mojtaba-arvin/ghif/rulesets/28536595 --input - <<'JSON'
{
  "name": "protected main",
  "target": "branch",
  "enforcement": "active",
  "conditions": {
    "ref_name": {
      "include": ["refs/heads/main"],
      "exclude": []
    }
  },
  "bypass_actors": [],
  "rules": [
    { "type": "deletion" },
    { "type": "non_fast_forward" },
    {
      "type": "required_status_checks",
      "parameters": {
        "do_not_enforce_on_create": false,
        "required_status_checks": [
          {
            "context": "Pull request policy gate",
            "integration_id": 15368
          }
        ],
        "strict_required_status_checks_policy": true
      }
    }
  ]
}
JSON
```

This keeps the no-delete/no-force-push rules and adds strict validation from the GitHub Actions app without introducing bypass actors. Do not claim required-at-merge enforcement until the updated ruleset is read back and a fresh PR confirms it.

There are no bot, merge-commit, or release-automation exceptions at this time. Keep any future exception narrow, explicit, tested, and documented.

## Historical audit and migration

The baseline history and PR audit found:

| Commit / PR | Subject | Result | Disposition |
|---|---|---|---|
| `c250de74a7e561c04911a10293829a13fc988cf9` | `Initial commit` | Invalid: not Conventional Commit format | Historical default-branch commit; preserve |
| `34ced30eda02640b04cedc7bf1f9a50dad34aa67` | `docs(readme): define Ghif product scope and roadmap` | Valid | PR #4 history |
| `8494b564138adaaca44a0ce23956662ac7c4d93b` | `docs(roadmap): define Ghif delivery phases` | Valid | PR #4 history |
| `b7aa16311ecf75c5630f30706a6fcd02530bc4ce` | `docs(architecture): define Ghif modular monolith boundaries` | Valid | PR #4 history |
| `e04c95dbae1ed15f0b45ddb6e30a0150a2c01f67` | `docs(contract): add provisional Remote Vault contract boundary` | Valid | PR #4 history |
| `63b93a14038d336486262f6ee33c72bfd5853783` | `docs(project): establish Ghif scope, architecture and delivery roadmap (#4)` | Valid | Merged squash commit on `main` |

PR #4 title `docs(project): establish Ghif scope, architecture and delivery roadmap` is valid. Its four original commits remain part of the PR record; the squash commit is the reachable main-history integration commit. The historical `Initial commit` is not rewritten.

This is a prospective policy. Do not amend, rebase, or force-push merged/shared history. Existing nonconforming messages remain historical findings; all new commits and PR titles must comply.

## Policy ownership

This document is the single normative source for commit messages. Agent and contributor guidance link here. Policy changes require updated validator/tests, CI, and migration notes.
