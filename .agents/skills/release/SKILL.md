---
name: release
description: Prepare a package-registry release vX.Y.Z of the root module: cut CHANGELOG.md, check the Go runtime, set the version in main.go, regenerate golden files, draft the release PR, the GitHub release notes and the post-release version bump, then track the downstream PRs that bots open after the tag (deployment, package storage, elastic-package, integrations), the deployment checks and any re-index. Use when asked to release package-registry, prepare a release, or cut the changelog for a version. Never tags, publishes or merges.
---

# package-registry release

This skill turns the README [Release](../../../README.md#release) checklist into steps. It
prepares and checks changes, drafts text for the maintainer and tracks the downstream PRs. It
**never** creates tags, GitHub releases or Docker images, pushes, opens or merges PRs, or
triggers pipelines unless the user asks for that specific step.

Scope: the root module (`github.com/elastic/package-registry`) only. `cmd/distribution` is
versioned separately and is out of scope.

A release is usually tracked in an issue that lists the versions and checks off each step
below. Link the PRs there as they appear.

## Step 0 — Decide the version

- Read the `unreleased` section of `CHANGELOG.md` and the `version` constant in `main.go`.
- Propose `X.Y.Z` following Semantic Versioning: a major bump for any entry under Breaking
  changes, minor for Added or Deprecated, patch for Bugfixes only (dependency bumps and CI
  changes are patch). `main.go` normally holds the next patch version, set by the previous
  release's post-release bump (Step 7). Flag it when the changelog calls for more than that, for
  example an Added entry while `main.go` holds a patch version.
- Confirm the version with the user before changing files.

## Step 1 — Release branch

From an up-to-date `main`, create a branch such as `release-vX.Y.Z` (ask before creating it if
the user has uncommitted work).

## Step 2 — Cut `CHANGELOG.md`

1. Rename the heading `## [unreleased](https://github.com/elastic/package-registry/compare/vA.B.C...main)`
   to `## [vX.Y.Z](https://github.com/elastic/package-registry/compare/vA.B.C...vX.Y.Z)`, where
   `vA.B.C` is the previous release.
2. Drop the empty subsections of that release.
3. Do not add a new `unreleased` block here: the post-release PR adds it (Step 7).
4. Check every entry in the release follows the [Changelog](../../../AGENTS.md#changelog) rules
   and report any that do not.

## Step 3 — Go runtime

1. Compare `.go-version` with the latest stable Go patch release
   (`curl -s 'https://go.dev/VERSION?m=text' | head -1`).
2. If a newer patch exists, set it in both `.go-version` and `ARG GO_VERSION` in `Dockerfile`,
   which must stay in sync, and add a Bugfixes entry `Update Go runtime to A.B.C.` linking the
   release PR. A Go minor bump needs agreement with the maintainers first: propose it, don't
   make it.

## Step 4 — Version and golden files

1. If `main.go` does not already hold `X.Y.Z`, set the `version` constant to it.
2. Run `mage writeTestGoldenFiles` and check that the only golden-file change is
   `service.version` in `testdata/generated/index.json` (none if `main.go` already held `X.Y.Z`).
3. Run `mage test`.

## Step 5 — Release PR

Draft the PR body with the `open-pull-request` skill, titled `chore: release vX.Y.Z` (add
`and update Go runtime to A.B.C` when Step 3 bumped it). Leave the changes uncommitted and hand
over the body unless the user asks you to commit, push or open it.

## Step 6 — GitHub release notes

After the release PR is merged, the maintainer creates the GitHub release `vX.Y.Z` on `main`;
the tag is created with it. Draft its notes from the `vX.Y.Z` changelog section, keeping the
subsections and PR links, as in
[v1.39.0](https://github.com/elastic/package-registry/releases/tag/v1.39.0). Do not create the
tag or release yourself.

CI then publishes `docker.elastic.co/package-registry/package-registry:vX.Y.Z` a few minutes after
the tag. Only this service image comes from this repo; the distribution images are built
downstream. Tell the user to check the image exists before Step 8.

## Step 7 — Post-release PR

This can be opened as soon as the GitHub release exists; it does not wait for Step 8. On a new
branch from `main`:

1. Add a fresh block above the `vX.Y.Z` section of `CHANGELOG.md`:

   ```markdown
   ## [unreleased](https://github.com/elastic/package-registry/compare/vX.Y.Z...main)

   ### Breaking changes

   ### Bugfixes

   ### Added

   ### Deprecated

   ### Known Issues

   ```
2. Set `version` in `main.go` to the next patch version `X.Y.(Z+1)`.
3. Run `mage writeTestGoldenFiles` and `mage test`.
4. Draft a PR titled `chore: post release vX.Y.Z`.

## Step 8 — Downstream PRs

Bots open these PRs after the tag; the `Downstream - Update package registry` step in
`.buildkite/pipeline.yml` triggers the deployment and image ones. Do not draft them by hand.
Find each one (for example `gh pr list -R <repo> --search 'X.Y.Z in:title'`), report its link,
state and CI status, and tell the user if one is missing after the tag. The user merges them.

| Order | Repository | Opened by | What it changes |
|---|---|---|---|
| 1 | Infrastructure repo, staging deployment | bot | package-registry image tag in the staging Helm values |
| 2 | Infrastructure repo, production deployment | bot | package-registry image tag in the production Helm values |
| 3 | Package storage repo | bot | registry image version in `docker/Dockerfile` |
| 3 | Package storage repo | Dependabot | `github.com/elastic/package-registry` in `go.mod` |
| any | `elastic/elastic-package` | updatecli | registry image version in `internal/stack/versions.go` |
| any | `elastic/integrations` | Dependabot | `github.com/elastic/package-registry` in `go.mod` |

Order matters:

1. Merge the staging deployment PR first, then production. Before each, check that the
   Terraform plan's only meaningful change is the image tag going from the previous version to
   `vX.Y.Z`.
2. Merge the two package storage PRs only after staging and production are merged and
   staging is verified (Step 9).
3. The elastic-package and integrations PRs can be merged at any point after the tag.

Dependabot may wait a few days before opening a bump; the user can trigger it at once from the
repo's Security → Dependabot page ("Check for updates").

## Step 9 — Verify deployments

Give the user this checklist; you cannot run it for them:

- Watch the deployment dashboards until staging, then production, is online with `vX.Y.Z`.
- Run the package storage validation scripts against staging, then production, and check
  there are no errors. Check endpoints both with and without the CDN.
- When the release changes responses or indexing, compare staging (new) with production (old)
  before production is updated, to catch regressions.
- Keep monitoring production for a while before closing the release.

## Step 10 — Re-index (only if needed)

Check the release's Added entries for new fields in `/search` or `/package/{name}/{version}`
responses. Newly published packages get them automatically; already published packages only get
them after the package storage indexing pipeline recreates the indices. If the release adds
such fields, tell the user a re-index is needed and which fields drive it. Do not trigger the
pipeline yourself.
