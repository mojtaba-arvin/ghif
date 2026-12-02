# Agent instructions

## Branch and commit policy

Before creating a human-authored task branch, create or reuse the relevant GitHub Issue in this repository. Follow the canonical [branch naming policy](docs/governance/branch-naming.md) and validate the exact proposed name with:

```sh
python3 scripts/check_branch_name.py <branch-name>
```

Do not include agent names, session IDs, dates, or opaque identifiers in branch names. Do not create human branches without a real issue number. Preserve historical branches and shared work; never force-push, reset, rewrite merged history, or delete ambiguous refs.

Follow the canonical [commit message policy](docs/governance/commit-messages.md) for all new commits and PR titles. Install the documented local commit hook and treat PR CI as the authoritative repository-side validation. A local hook is advisory and may be bypassed; CI validates after a PR exists. Do not claim merge enforcement unless GitHub branch protection/rulesets require the aggregate gate and that setting has been verified.

## General safety

- Work only in the explicitly requested repository and issue scope.
- Never commit directly to `main`.
- Never bypass branch protection, required checks, or reviews.
- Preserve authorship and existing history. Do not amend or rewrite merged, shared, or open-PR commits without explicit authorization.
- Report tests, checks, reviews, merges, and releases only with exact evidence.
