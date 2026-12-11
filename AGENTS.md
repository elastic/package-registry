# Elastic Package Registry - AI Assistant Instructions

## Build, Test, and Lint

This project uses [Mage](https://magefile.org) as its build tool. Run `mage` without arguments to see all available targets.

### Common Commands

```bash
# Build
mage build                # Build package-registry binary
go run .                  # Run directly without building

# Test
mage test                 # Run all tests
go test ./...             # Alternative: run all tests
go test -v ./packages     # Run tests for specific package
go test . -generate       # Regenerate golden test files (after adding test packages)

# Lint/Check
mage check                # Run all checks (format, license headers, mod tidy, staticcheck)
mage format               # Format code and add license headers
mage staticcheck          # Run static analysis

# Clean
mage clean                # Remove build artifacts
```

### Docker

```bash
mage dockerBuild main     # Build Docker image with tag "main"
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
- Cache headers configured per endpoint

### Configuration

- Config file: `config.yml` (see `config.reference.yml` for all options)
- Flags can be set via environment variables: `EPR_<FLAG_NAME_UPPERCASE>`
  - Example: `EPR_DRY_RUN=true` is equivalent to `-dry-run`
- Default config includes cache times, paths, and feature flags

### Testing

Test packages are stored in `testdata/package/` with various scenarios (e.g., `defaultrelease`, `dataset_is_prefix`, `agent_version`). When adding new test packages:

1. Add the package directory under `testdata/package/`
2. Run `mage writeTestGoldenFiles` to regenerate expected test outputs
3. Commit both the test package and updated golden files

## Conventions

### Code Style

- **Tabs for indentation** in Go files (enforced by `.editorconfig`)
- **License headers** required on all `.go` files (use `mage format` to add)
- **Import grouping**: Elastic packages (`github.com/elastic`) grouped after third-party
- Run `mage check` before committing to ensure formatting and licensing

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

### CI shell script tests (bats)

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

### Package Structure

Packages follow the [package-spec](https://github.com/elastic/package-spec) specification. Changes to package structure should be proposed to package-spec first.

### Storage Indexers

When working with Storage Indexers (cloud storage backend):
- Use `dev/launch_fake_gcs_server.sh` to test locally with fake GCS
- Use `dev/launch_epr_service_storage_indexer.sh` to run EPR with storage indexer enabled
- Test data: `storage/testdata/search-index-all-full.json`

### Module Layout

The repository contains two Go modules, both managed together:

- `.` — `github.com/elastic/package-registry` (the registry server)
- `cmd/distribution` — `github.com/elastic/package-registry/cmd/distribution` (the distribution download tool)

Both are listed in `magefile.go`'s `modules` var (line 51), so `mage test`,
`mage check`, and `mage modTidy` cover both. **`cmd/distribution` must remain
fully independent of the parent module** — it must not gain a `require
github.com/elastic/package-registry` dependency or a `replace` directive,
because either breaks `go install github.com/elastic/package-registry/cmd/distribution@latest`.

### Release Process

Releases are tagged via GitHub releases. After tagging:
1. CI builds and publishes Docker image as `docker.elastic.co/package-registry/package-registry:vX.Y.Z`
2. Update version in dependent projects (elastic/integrations, elastic/elastic-package)
3. See README "Release" section for full checklist

### Monitoring

- **APM**: Instrumented with Elastic APM Go Agent (configure via `ELASTIC_APM_*` env vars)
- **Metrics**: Prometheus metrics available at `/metrics` (enable with `-metrics-address`)
- **Profiling**: HTTP profiler available with `-httpprof` flag
- **Debugging**: Enable with `-log-level debug` or `EPR_LOG_LEVEL=debug`

## Version

Current version: check the `version` constant in `main.go`.
