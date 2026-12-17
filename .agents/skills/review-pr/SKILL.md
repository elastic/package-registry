---
name: review-pr
description: Review a package-registry pull request or branch for completeness and correctness, the way an @elastic/ecosystem reviewer would. Use when the user asks to review a PR, check their branch is ready to merge, verify they have not missed required changes (changelog, docs, golden files, tests), or wants a pre-submission checklist. Accepts a PR number, a branch name, or no argument (current branch vs main).
---

# package-registry PR review

**Read-only.** No edits, no state-changing git commands (commit, push, checkout, reset, stash,
merge, rebase), no posting. Describe issues; do not fix them. The only file it writes is the
report (Step 5); golden files regenerated in Step 4 are restored before finishing.

Input: a PR number, a branch name, or nothing (current branch vs `main`). PR numbers need an
authenticated `gh` CLI.

## Step 1 — Resolve the target

**If a PR number was given** (e.g., `2340`):

```bash
gh pr view 2340 --repo elastic/package-registry --json headRefName,baseRefName,title,url,body
git fetch origin pull/2340/head
git diff <baseRefName>...FETCH_HEAD --stat
git diff <baseRefName>...FETCH_HEAD
```

Use `origin/<baseRefName>` if the local base branch is behind. Keep the PR body: the checklist
asks whether it states downstream impact, references an agreed issue or proposal document and fills in the Generative
AI disclosure.

**If a branch name was given** (e.g., `my-feature`):

```bash
git diff main...<branch> --stat
git diff main...<branch>
```

**If no argument was given** (review the current branch):

```bash
git branch --show-current          # confirm we are not on main
git diff main...HEAD --stat
git diff main...HEAD
git status --short                 # uncommitted changes are part of the review
```

If the current branch is `main` and no argument was given, report that there is nothing to review.

## Step 2 — Categorise changed files

Bucket each changed file into one or more categories:

| Category | File pattern |
| --- | --- |
| **Server Go** | root `*.go`, `packages/**`, `proxymode/**`, `storage/**`, `internal/**`, `archiver/**`, `metrics/**`, `categories/**`, `workers/**` (Go files) |
| **Test packages** | `testdata/package/**`, `testdata/second_package_path/**`, `testdata/local-storage/**` |
| **Golden files** | `testdata/generated/**`, `packages/testdata/**`, `storage/testdata/**` |
| **Distribution tool** | `cmd/distribution/**` |
| **CI** | `.buildkite/**` (scripts and their bats tests under `.buildkite/scripts/**`) |
| **Docs and config** | `README.md`, `docs/**`, `config*.yml`, `cmd/distribution/README.md` |
| **Changelog** | `CHANGELOG.md` |
| **Dependencies** | `go.mod`, `go.sum`, `cmd/distribution/go.mod`, `cmd/distribution/go.sum`, `.go-version`, `Dockerfile` |

Use the categories internally to pick checklist sections; do not paste the categorised file list
into the report unless it clarifies an extra-review item.

## Step 3 — Run the checklist

For each category found, work through the matching section of
[references/checklist.md](references/checklist.md). Each section links to the rules in
[AGENTS.md](../../../AGENTS.md), the single source of truth; read the linked section when an
item needs detail.

Always run the **Changelog** and **Docs in sync** sections. Run **Server Go** whenever server Go
changes, and **Contribution process** when a package manifest field is added or changed.

## Step 4 — Run local validation, scoped by change

Run what applies; note `skipped` for anything that cannot run (no toolchain, no network). Run
commands against the code under review: for a PR or another branch that is not checked out,
validation can only cover the diff by reading it — say `skipped (not checked out)` rather than
checking it out.

- **Always**:
  ```bash
  go test ./...
  (cd cmd/distribution && go test ./...)
  mage staticcheck
  ```
- **`packages/`, `testdata/` or `storage/testdata/` changed**: check the golden files are up to date.
  ```bash
  mage writeTestGoldenFiles
  git diff --exit-code testdata packages/testdata storage/testdata
  ```
  A non-empty diff means the committed golden files are stale. Then run
  `git restore testdata packages/testdata storage/testdata`. Skip this check (and say so) if
  those paths already had uncommitted changes before you ran it.
- **`.buildkite/scripts/` changed**: `make bats-tester`.
- **`mage check`**: only when `git status --short` is empty, because it fails on an uncommitted
  tree by design.

## Step 5 — Write the report

Write a **short** report to `.agents/review-pr-output-<target>.md`, where `<target>` is the PR
number (e.g. `.agents/review-pr-output-2340.md`) or, for a branch, the branch name with `/`
replaced by `-`. The file is gitignored. A new run for the same target overwrites the previous
one. Plain text only (no emoji). Aim for one screen.

Include **only** what follows. Omit empty sections entirely.

```markdown
# PR review: <branch or PR title>
<!-- reviewed: <ISO date> -->

## Scope

At most 2–4 bullets on what the diff changes, only if that context helps a reviewer.

## Extra review

Bullets only for items that need human attention: checklist gaps, blockers, open questions, or
parts of the change that are easy to get wrong. Each bullet: `blocker`, `suggestion` or
`question`, then `path:approximate-line`, then one sentence.

If there is nothing to flag and validation passed, a single line instead:

No items flagged for extra review.

## Validation

One line per command, e.g. `go test ./...: pass`. Use `fail` or `skipped` as appropriate. On
failure add a short excerpt (failing test name or error lines), not the full log.
```

A missing `CHANGELOG.md` entry for a user-visible change, a removed or renamed response field,
stale golden files, and a failing test are `blocker`s.

Do not add per-topic sections when there is nothing to say, paste successful command output, or
list files that look fine. Do not post the report anywhere.

After writing the file, print:

```
Review written to .agents/review-pr-output-<target>.md
```
