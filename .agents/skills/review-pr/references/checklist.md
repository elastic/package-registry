# package-registry PR Review Checklist

Review items grouped by changed-file category. The rules and rationale live in
[AGENTS.md](../../../../AGENTS.md); each section links to the one to apply. Do not restate rules
here — update AGENTS.md instead.

## Pull request description (always, when reviewing a PR)

Rules: [Contribution Process](../../../../AGENTS.md#contribution-process), [Pull Requests](../../../../AGENTS.md#pull-requests).

- [ ] A PR from outside Elastic references an agreed issue or proposal document.
- [ ] The Generative AI disclosure section has one item ticked, and names the tool and model when AI was used.

## Changelog (always)

Rules: [Changelog](../../../../AGENTS.md#changelog).

- [ ] A change that needs an entry has one, in the right `unreleased` subsection and in the required format.

## Docs in sync (always)

Rules: [Docs in Sync](../../../../AGENTS.md#docs-in-sync).

- [ ] Changed flags, endpoints, config keys, image tags or CI behaviour are reflected in the docs listed there.

## Contribution process

When: a new or changed package manifest field.
Rules: [Contribution Process](../../../../AGENTS.md#contribution-process).

- [ ] The PR links the package-spec change or version.
- [ ] Type, carrying package types or data streams, and omitted-when-unset match the spec.

## Server Go

Rules: [API Compatibility](../../../../AGENTS.md#api-compatibility), [Indexer Parity](../../../../AGENTS.md#indexer-parity), [Operational Concerns](../../../../AGENTS.md#operational-concerns), [Security](../../../../AGENTS.md#security), [Testing Assertions](../../../../AGENTS.md#testing-assertions), [Go Style](../../../../AGENTS.md#go-style).

- [ ] No response field is removed or renamed; new fields keep responses for other packages unchanged.
- [ ] Query parameter semantics are unchanged, or the change is called out as breaking.
- [ ] The PR states downstream impact when the API Compatibility rule requires it.
- [ ] A new field or filter is handled in every indexer and in proxy mode, or the PR explains why not.
- [ ] Logging, metrics and cache headers follow the operational rules.
- [ ] File, archive and signature handling is safe against traversal, zip-slip and unbounded reads.
- [ ] Tests use `require` only for blocking checks.
- [ ] New files have the license header; imports are grouped.

## Performance

When: a change to loading, updating, filtering, sorting or encoding packages.
Rules: [Operational Concerns](../../../../AGENTS.md#operational-concerns) (Resource use); patterns in [docs/performance.md](../../../../docs/performance.md).

- [ ] No new work for every version in filters, sorts or `applyDelta` (parsing, allocating, building strings or errors) that could run once when loading, or once per distinct value per request.
- [ ] New data kept for every version is justified.
- [ ] The failing case of each new check is measured, not assumed from what it returns.
- [ ] Published `*Package` values are not modified (only copies), and per-request state stays local to the request.
- [ ] Before/after benchmark results against the production index, compared with benchstat, unaffected cases included ([docs/benchmarks.md](../../../../docs/benchmarks.md)).
- [ ] An allocation fix is locked in with a `testing.AllocsPerRun` test, and a change made only for performance keeps responses byte-identical.

## Test packages and golden files

Rules: [Test Packages and Golden Files](../../../../AGENTS.md#test-packages-and-golden-files), [Indexer Parity](../../../../AGENTS.md#indexer-parity).

- [ ] Behaviour changes in package handling come with a test package scenario.
- [ ] Golden files are regenerated and committed with the scenario.
- [ ] The golden diff only reflects the intended change.
- [ ] Storage index fixtures are updated when the storage indexers need the field.

## Distribution tool (`cmd/distribution/**`)

Rules: [Module Layout](../../../../AGENTS.md#module-layout), [Docs in Sync](../../../../AGENTS.md#docs-in-sync).

- [ ] `cmd/distribution/go.mod` gains no `require` of the parent module and no `replace` directive.
- [ ] `cmd/distribution/README.md` matches changed flags or config.

## CI (`.buildkite/**`)

Rules: [CI Shell Script Tests](../../../../AGENTS.md#ci-shell-script-tests), [Safety for Agents](../../../../AGENTS.md#safety-for-agents).

- [ ] Changed scripts in `.buildkite/scripts/` have bats coverage.
- [ ] Every external command in the tests is stubbed; `BUILDKITE_*` variables are set explicitly.

## Dependencies (`go.mod`, `go.sum`, `.go-version`, `Dockerfile`)

Rules: [Build, Test, and Lint](../../../../AGENTS.md#build-test-and-lint), [Changelog](../../../../AGENTS.md#changelog), [Module Layout](../../../../AGENTS.md#module-layout).

- [ ] A Go version change updates `.go-version` and the `Dockerfile` together.
- [ ] A Go runtime update has a Bugfixes changelog entry.
- [ ] Both modules stay tidy.
