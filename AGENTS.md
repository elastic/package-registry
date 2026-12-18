# Elastic Package Registry - AI Assistant Instructions

Contribution rules for people and agents. Change rules here; other docs link to these sections.
Rules for AI-assisted contributions are in [AI.md](AI.md).

## Agent Skills

Skills live in `.agents/skills/`. `.claude/skills`, `.github/skills` and `.cursor/skills` are
symlinks to it.

- `review-pr`: read-only review of a PR number, a branch, or the current branch against `main`.
  Writes a gitignored report to `.agents/review-pr-output-<target>.md`.
- `open-pull-request`: drafts a PR body from `.github/PULL_REQUEST_TEMPLATE.md`.
- `release`: prepares a registry release (changelog, version, release PR, downstream bumps).
  It never tags or publishes.

## Build, Test, and Lint

This project uses [Mage](https://magefile.org) as its build tool. Run `mage` without arguments to see all available targets.

### Common Commands

```bash
# Build
mage build                # Build package-registry binary
mage buildFIPS            # Build against the Go FIPS 140-3 crypto module (see docs/fips.md)
go run .                  # Run directly without building

# Test
mage test                 # Run all tests (both modules)
go test ./...             # Root module only
go test -v ./packages     # Run tests for specific package
mage testFIPS             # Run tests with GODEBUG=fips140=only
mage writeTestGoldenFiles # Regenerate golden test files (after adding test packages)

# Benchmarks (see docs/benchmarks.md; CI does not run them)
go test -run '^$' -bench . -benchmem ./storage ./internal/storage .

# Lint/Check
mage check                # Run all checks (format, license headers, mod tidy, staticcheck)
mage format               # Format code and add license headers
mage staticcheck          # Run static analysis

# Clean
mage clean                # Remove build artifacts
```

The Go version is pinned in `.go-version` (and must match the `Dockerfile`; `mage check`
verifies this), not in `go.mod`.

### Docker

```bash
mage dockerBuild main     # Build Docker image with tag "main"
mage dockerBuildFIPS main # Build the FIPS Docker image (see docs/fips.md)
docker run --rm -it -p 8080:8080 docker.elastic.co/package-registry/package-registry:main
```

## Architecture Overview

### Core Concepts

**Package Registry** is an HTTP service that serves Elastic integration packages to Kibana/Fleet. It has two main phases:

1. **Indexing**: Loading and indexing package metadata from various sources
2. **Serving**: HTTP endpoints to search and retrieve packages

### Key Components

**Indexers** (`indexer.go`, `storage/indexer.go`)
- Abstract interface for loading packages from different sources
- Multiple indexers can be combined via `CombinedIndexer`
- Three implementations:
  - **File System Indexer**: Reads packages from local directories/zip files (default)
  - **Storage Indexer**: Loads packages from Google Cloud Storage into memory
  - **SQL Storage Indexer**: Loads packages from GCS into SQLite (technical preview)

**Proxy Mode** (`proxymode/`)
- Allows EPR to forward requests to another registry endpoint (e.g., production EPR)
- Combines local packages with remote packages
- Useful for development/testing with production package data
- Enable with `-feature-proxy-mode=true` and `-proxy-to=https://epr.elastic.co`

**Packages** (`packages/`)
- Core data structures for package metadata (`Package`, `DataStream`, `PolicyTemplate`)
- Handles package versioning with semantic versioning
- Supports package discovery, filtering, and resolution

**Handlers** (`handler.go`, `search.go`, `categories.go`, `index.go`)
- HTTP endpoint implementations
- Most endpoints serve pre-generated static content
- `/search` and `/categories` are dynamic (support query parameters)

### Configuration

- Config file: `config.yml` (see `config.reference.yml` for all options)
- Flags can be set via environment variables: `EPR_<FLAG_NAME_UPPERCASE>`
  - Example: `EPR_DRY_RUN=true` is equivalent to `-dry-run`
- Default config includes cache times, paths, and feature flags

## Contribution Rules

### Contribution Process

Contributors outside Elastic agree on the approach before writing code, on a proposal shared
with the Ecosystem team: an issue, or a document that describes the solution. Their pull requests
reference an issue labeled `help wanted` or `good first issue`, or the issue or document where a
maintainer has agreed to the approach. Other issues are usually already planned by the Elastic
team: a newly opened issue or document is not an invitation to submit a fix. Pull requests
without that agreement may be closed without review. Agents do not open such a pull request; if
no agreed proposal exists, stop and tell the user to propose the change on an issue first.

Packages follow the [package-spec](https://github.com/elastic/package-spec) specification.
Changes to package structure are proposed to package-spec first; the registry follows.

A PR that exposes a new manifest field:

- Links the package-spec PR or the spec version that introduced the field.
- Mirrors the spec's semantics: the field's type, which package types or data streams carry it,
  and that it is omitted when the package does not set it.

### API Compatibility

Kibana/Fleet, elastic-package and the integrations CI consume the registry's responses.

- Never remove or rename a response field.
- New response fields use `omitempty`, so responses for packages without the field stay
  byte-identical.
- Keep the semantics of the existing `/search`, `/categories` and `/package` query parameters.
- State the downstream impact on Kibana/Fleet, elastic-package and integrations in the PR
  description whenever a response shape, endpoint, query parameter or the Docker image changes.

### Indexer Parity

Package fields and filters behave the same in every indexer:

- the file system indexer (`packages/`),
- the storage indexer (`storage/indexer.go`),
- the SQL storage indexer (`internal/database`, `internal/storage`),
- proxy mode (`proxymode/`), which merges remote responses with local packages.

When the storage index format needs a new field, update
`storage/testdata/search-index-all-full.json` (and the smaller fixtures that the affected tests
read) so the storage indexers are tested with it.

To exercise the storage indexers locally, use `dev/launch_fake_gcs_server.sh` and
`dev/launch_epr_service_storage_indexer.sh` (see [docs/storage_indexers.md](docs/storage_indexers.md)).

### Test Packages and Golden Files

Test packages live in `testdata/package/` (e.g. `defaultrelease`, `dataset_is_prefix`,
`agent_version`). For a change in package handling:

1. Add a scenario: a new package or version under `testdata/package/`, or a field on an existing
   one when that is the smallest change that proves the behaviour.
2. Run `mage writeTestGoldenFiles`. It runs `go test . -generate` and
   `go test ./packages/... -generate`, which rewrite `testdata/generated/` and `packages/testdata/`.
3. Commit the test package and the updated golden files together.

Golden diffs must only reflect the intended change: a new field appears where the scenario sets
it, and nowhere else. Unrelated churn in `testdata/generated/*.json` means the change leaks into
responses it should not touch.

### Testing Assertions

When using testify for test assertions:
- Use **`require`** only for blocking assertions that would cause panics if they fail (e.g., nil checks before dereferencing)
- Use **`assert`** for all other assertions so multiple checks can run in the same test
- This approach provides better test failure visibility by showing all failing assertions at once

Example:
```go
// Use require for blocking checks
require.NotNil(t, result)           // Must pass or dereferencing will panic
require.NoError(t, err)             // Must pass or result may be invalid

// Use assert for validation checks
assert.Equal(t, "expected", result.Name)
assert.True(t, result.IsValid)
assert.Len(t, result.Items, 3)
```

### Logging fields

Logs are written as ECS JSON (`ecszap`) and ingested into a logs data stream with dynamic
mapping. A field is mapped either as a value or as an object, never both: once `cursor.current`
has been indexed, `cursor` is an object, and any line that logs a bare `cursor` value is
rejected at ingest (and the other way round). Rejected lines are lost silently. When adding or
reviewing a log line:

- **Never use one key as both a value and a prefix.** `elapsed.time` together with
  `elapsed.time.human` breaks, even in the same line. Use sibling keys (`event.duration`,
  `elapsed.human`).
- **Never log a bare ECS field set** such as `package`, `url`, `event`, `http`, `file`,
  `source`, `service` or `user_agent`. Use a leaf field instead: `package.name`,
  `package.version`, `url.full`, `http.request.method`, `event.duration`.
- **Prefer ECS fields when one fits**, for example `event.duration` (nanoseconds, via
  `zap.Duration`) for elapsed time.
- **Registry-specific fields are objects too.** `cursor.*`, `delta.*` and `index.*` are
  already logged with subfields, so use `cursor.current` / `cursor.next`, never `cursor`.
- **Namespace keys you don't control.** Third-party loggers adapted to zap (for example
  `go-retryablehttp` in `proxymode/logger.go`) map known keys to ECS and prefix the rest
  (`retryablehttp.<key>`).
- **Errors are safe.** Use `zap.Error(err)`; `ecszap` writes it as the ECS `error.*` object.
  Don't log a string under `error`.
- Before adding a new key, `grep` for it as a prefix (`"<key>.`) and as a full key (`"<key>"`)
  across the repo; `debug` lines count too, since they are ingested when debug is enabled.

### CI Shell Script Tests

The shell scripts in `.buildkite/scripts/` are covered by [bats](https://github.com/bats-core/bats-core)
tests in `.buildkite/scripts/tests/`. Run them with `make bats-tester` (pretty output) or
`make bats-tester-ci` (JUnit report); `make bats` installs the helper libraries.

- Each test writes the code under test into a `command.sh` and runs it with
  `bash -e -u -o pipefail` (the pipeline's flags) via `${test_command}`, so scripts are
  exercised the way CI runs them.
- Any external command a script invokes MUST be stubbed so no test ever reaches the network,
  the registry, or the Docker daemon. Use `_mock_docker` or `_create_stub` (stubs are
  executables placed first on `PATH`). As a safety net, `_common_setup` installs a default
  `docker` stub that fails the test if called without `_mock_docker`.
- The base publish path captures the signing digest from the `docker buildx build`
  `--metadata-file`, so its tests need no crane. The distribution retag path
  (`publish-distribution.sh`) instead resolves digests with `crane digest`, so its tests
  (`publish-distribution.bats`) load `setup_distribution_command` and call `_install_fake_crane`
  to stub crane. Keep that helper there, local to the distribution tests, so the shared
  `setup_command.bash` stays crane-free.
- Set the `BUILDKITE_*` variables explicitly in each test (via `_set_buildkite_env`); never
  rely on values inherited from the surrounding build.

### Operational Concerns

- **Logging**: ECS-compliant, through zap and `ecszap` (`internal/util/logging.go`). Log errors
  with `zap.Error(err)` so they land in ECS `error.*` fields, not as formatted strings.
- **Metrics**: Prometheus metrics are defined in `metrics/`. New request paths or background
  work that matters in production get a metric there.
- **Cache headers**: set per endpoint from the `cache_time.*` settings (see
  `config.reference.yml`). New endpoints pick an existing setting or add one there.
- **Resource use**: production keeps every published package version in memory (over 16k, and
  growing), twice during a full reload ([docs/performance.md](docs/performance.md)).
  - Data added per package version is multiplied by the number of versions.
  - In request filters, sorts and `applyDelta` (which blocks requests), avoid parsing or
    allocating per package version when it can be done once: parse when loading
    (`setRuntimeFields`), or remember the result per request by distinct value.
  - Requests share the `*Package` values they read, also after `Indexer.Get` returns: never
    change a published package (change a copy), and keep per-request state local to the request.
  - Lock allocation fixes in with a `testing.AllocsPerRun` test: CI doesn't run benchmarks.
  - For changes to indexing, filtering, sorting or response encoding, run the benchmarks before
    and after against the production index, compare them with benchstat
    ([docs/benchmarks.md](docs/benchmarks.md)). Responses change only where the change intends
    to: a change made only for performance keeps them byte-identical.
- **APM**: instrumented with the Elastic APM Go Agent (configure via `ELASTIC_APM_*` env vars).
- **Prometheus endpoint**: `/metrics`, enabled with `-metrics-address`.
- **Profiling**: HTTP profiler available with the `-httpprof` flag.
- **Debugging**: enable with `-log-level debug` or `EPR_LOG_LEVEL=debug`.

### Security

Code that serves files, reads archives (`archiver/`) or handles signatures is checked for path
traversal, zip-slip and unbounded reads. Paths derived from requests or archive entries are
cleaned and confined to their root, and reads from archives or remote responses are size-limited.

### Safety for Agents

- Never write to real GCS buckets or to the production registry (`epr.elastic.co`).
- Use `dev/launch_fake_gcs_server.sh` for anything that needs a bucket.
- Treat proxy mode as read-only: it may fetch from the upstream registry, never modify it.

### Changelog

User-visible changes add an entry to `CHANGELOG.md` under the matching subsection of the
`unreleased` section: Breaking changes, Bugfixes, Added, Deprecated or Known Issues.

- The entry is one sentence (a second one is fine for the omitted-when-unset note) and ends with
  a period.
- It ends with a full PR link: `[#N](https://github.com/elastic/package-registry/pull/N)`.
- Not needed for dependency bumps, CI-only or docs-only changes. Go runtime updates do get a
  Bugfixes entry.

### Docs in Sync

Update the docs in the same PR when the change touches what they describe:

- `README.md`: flags, endpoints, Docker image tags, CI and publishing behaviour.
- `docs/*.md`: storage indexers, FIPS, benchmarks, performance (how production loads, updates
  and serves the index).
- `cmd/distribution/README.md`: the distribution tool.
- `config.reference.yml`: config keys and their defaults.

### Go Style

- **License headers** required on all `.go` files (use `mage format` to add).
- **Tabs for indentation** in Go files (enforced by `.editorconfig`).
- **Import grouping**: Elastic packages (`github.com/elastic`) grouped after third-party.
- Run `mage format` before committing. `mage check` fails on an uncommitted tree, so run it
  after committing to confirm formatting and licensing.

### Module Layout

The repository contains two Go modules, both managed together:

- `.` — `github.com/elastic/package-registry` (the registry server)
- `cmd/distribution` — `github.com/elastic/package-registry/cmd/distribution` (the distribution download tool)

Both are listed in `magefile.go`'s `modules` var, so `mage test`, `mage check`, and
`mage modTidy` cover both. **`cmd/distribution` must remain fully independent of the parent
module** — it must not gain a `require github.com/elastic/package-registry` dependency or a
`replace` directive, because either breaks
`go install github.com/elastic/package-registry/cmd/distribution@latest`.

### Pull Requests

- Fill in the [PR template](.github/PULL_REQUEST_TEMPLATE.md), including the **Generative AI
  disclosure** section ([AI.md](AI.md#disclose-your-use-of-ai)).

### Releases

Root module only. Follow the README [Release](README.md#release) section; the `release` skill
automates it.

## Version

Current version: check the `version` constant in `main.go`.
