---
name: open-pull-request
description: Draft a package-registry pull request body that follows .github/PULL_REQUEST_TEMPLATE.md, with a concise What/Why, a verified checklist, related issue links, downstream impact and a proposed squash commit message. Use when the user asks to open a PR, create a pull request, or write a PR description.
---

# Open pull request

1. **Read the template** at `.github/PULL_REQUEST_TEMPLATE.md`. The body **must** use the same
   section headings and checklist structure (do not rename sections or drop checklist items).

2. **Gather facts (short):**
   - Diff the branch against `main` (`git diff main...HEAD --stat`, then the diff itself).
   - Summarise **what** changed in a few tight bullets, pointing at paths or endpoints rather
     than narrating.
   - Summarise **why** in 1–3 sentences (motivation, risk or user impact).

3. **Related issues / PRs / other repos:**
   - Parse the user's request and recent commits (`git log --oneline main..HEAD`, plus
     `git log --format=%B main..HEAD` if needed) for URLs, `#123`, `owner/repo#123`, or
     `Closes` / `Fixes` / `Relates`.
   - For a new manifest field, include the package-spec PR or version
     ([AGENTS.md](../../../AGENTS.md#contribution-process)).
   - If the author is outside Elastic, apply the agreed-proposal rule in
     [Contribution Process](../../../AGENTS.md#contribution-process).
   - If nothing is found, **ask once** whether to link related issues, PRs or repositories, and
     merge the answer into **Related issues** using the template's bullet style
     (`Closes #…`, `Relates #…`).

4. **Checklist:** copy the template's checklist verbatim. Mark `[x]` only when verified from the
   diff or file tree (for example, a `CHANGELOG.md` hunk under `unreleased`, a new directory in
   `testdata/package/`, regenerated files in `testdata/generated/`). Leave unverified items `[ ]`.
   Strike through items that do not apply with `~~...~~`; do not delete them.

5. **Downstream impact:** when the change triggers the downstream-impact rule in
   [API Compatibility](../../../AGENTS.md#api-compatibility), add one line under
   **Why is it important?** on the impact for Kibana/Fleet, elastic-package and integrations.
   Say "none" explicitly when a response change is additive and omitted for packages that do not
   set the field.

6. **Proposed commit message:** fill the template's section with a fenced block the maintainer can
   paste when squash-merging. Use the PR title as its first line, wrap the body at ~72
   characters, and describe the change as a whole, not the list of branch commits.

7. **Generative AI disclosure** ([Pull Requests](../../../AGENTS.md#pull-requests),
   [AI.md](../../../AI.md#disclose-your-use-of-ai)): tick one of the template's two items. If the
   PR was drafted or generated with AI assistance, tick the second and complete it with the
   assistant (and model, if known) and how it was used. Do not invent a tool or model name.

8. **Output:** a single Markdown body (no title line) usable with `gh pr create --body-file`,
   plus the suggested PR title. Open the PR with `gh` only if the user asks; otherwise hand over
   the Markdown.

## Example

````markdown
## What does this PR do?

- Adds `metadata.group` to `/search` and `/package/{name}/{version}`, read from `group.yml`.
- Adds the `nginx_otel_grouped` test package and regenerates golden files.

## Why is it important?

Fleet needs the group title and icons to render grouped packages.

Downstream impact: none for packages without `group.yml`; the field is omitted.

## Checklist

- [x] I have added tests, a test package under [`testdata/package`](https://github.com/elastic/package-registry/tree/main/testdata/package) and regenerated golden files (`mage writeTestGoldenFiles`) where needed.
- [x] I have added an entry to [`CHANGELOG.md`](https://github.com/elastic/package-registry/blob/main/CHANGELOG.md).
- [ ] ~~I have updated the docs (README, `docs/`, `cmd/distribution/README.md`, `config.reference.yml`).~~
- [x] I have considered the downstream impact on Kibana/Fleet, elastic-package and integrations.
- [ ] ~~I have run the [benchmarks](https://github.com/elastic/package-registry/blob/main/docs/benchmarks.md) and included the results where the change affects indexing, filtering, sorting or response encoding.~~

## Generative AI disclosure

- [ ] No generative AI tool was used to create this contribution.
- [x] A generative AI tool was used. Tool(s), model(s), and how they were used: Claude Code (Claude Opus 5.5) drafted the change and the tests, which I reviewed and ran locally.

## Related issues

- Relates elastic/package-spec#1234

## Proposed commit message

```
feat: add group metadata from group.yml to package responses

Read title, description and icons from the group.yml carried by built
group member packages and expose them as metadata.group in search and
package responses. Packages without group.yml omit the field.
```
````
