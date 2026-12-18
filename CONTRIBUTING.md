# Contributing to the Elastic Package Registry

This guide walks you through setting up the repository, making a change and getting it reviewed.
The rules a change must follow (API compatibility, changelog format, test packages, CI scripts
and so on) are in [AGENTS.md](AGENTS.md). This guide links to them and does not repeat them.

## Discuss before you code

Please propose your idea before you start writing code, on a GitHub issue or in a document that
describes the solution, shared with the Ecosystem team. If there is none for your idea, open an
issue and wait for a maintainer to agree on the approach. Somebody may already be working on it,
or there may be complexities you should know about before starting. There are often several ways
to fix a problem, and it is important to agree on the right approach before spending time on a
pull request that cannot be merged.

We label issues where community contributions are particularly welcome with `help wanted`, and
issues suitable for new contributors with `good first issue`. Pull requests from contributors
outside Elastic need such an issue, or an issue or proposal document where a maintainer agreed
to the approach ([Contribution Process](AGENTS.md#contribution-process)).

## Setup

- **Go**: the version is pinned in [`.go-version`](.go-version), not in `go.mod`. With
  [GVM](https://github.com/andrewkroh/gvm), as used in CI:

  ```bash
  eval "$(gvm $(cat .go-version))"
  ```

- **Mage**: the build tool. Install it with `go install github.com/magefile/mage@latest`, then
  run `mage` with no arguments to list the targets.
- **Docker** (optional): to build images and to run the fake GCS server for the storage indexers.
- **bats** (optional): only if you change scripts in `.buildkite/scripts/`. `make bats` installs
  it locally.

## Repository layout

There are two Go modules: the registry server at the root and the distribution download tool in
`cmd/distribution`, which must stay independent of the root module. See
[Architecture Overview](AGENTS.md#architecture-overview) and
[Module Layout](AGENTS.md#module-layout).

## Running the registry locally

```bash
go run .              # serves the test packages listed in config.yml
mage build            # or build ./package-registry
```

The registry listens on `localhost:8080`. Try `curl localhost:8080/search`.

- To combine local packages with production packages, enable
  [proxy mode](README.md#proxy-mode).
- To test the storage indexers without a real bucket, follow
  [docs/storage_indexers.md](docs/storage_indexers.md), which uses
  `dev/launch_fake_gcs_server.sh`. Never point local runs at real buckets
  ([Safety for Agents](AGENTS.md#safety-for-agents)).
- To try the registry with Kibana, see [Testing with Kibana](README.md#testing-with-kibana).

## Making a change

1. Branch from `main`.
2. Make the change, following [Contribution Rules](AGENTS.md#contribution-rules). Changes to
   package structure start in [package-spec](https://github.com/elastic/package-spec)
   ([Contribution Process](AGENTS.md#contribution-process)).
3. If the change affects how packages are read or served, add a scenario under
   `testdata/package/` and regenerate the golden files with `mage writeTestGoldenFiles`
   ([Test Packages and Golden Files](AGENTS.md#test-packages-and-golden-files)).
4. Add a `CHANGELOG.md` entry for user-visible changes ([Changelog](AGENTS.md#changelog)) and
   update the docs the change touches ([Docs in Sync](AGENTS.md#docs-in-sync)).

## Testing your changes

```bash
mage test             # tests for both modules
mage check            # format, license headers, go mod tidy, staticcheck
make bats-tester      # only when .buildkite/scripts/ changed
```

Run `mage check` after committing ([Go Style](AGENTS.md#go-style)).

For changes to indexing, filtering, sorting or response encoding, compare the benchmarks before
and after the change as described in [docs/benchmarks.md](docs/benchmarks.md)
([Operational Concerns](AGENTS.md#operational-concerns)); [docs/performance.md](docs/performance.md)
has the patterns that keep those costs down.

## Opening a pull request

- Fill in [the PR template](.github/PULL_REQUEST_TEMPLATE.md) ([Pull Requests](AGENTS.md#pull-requests)).
- State the downstream impact when the API or the Docker image changes
  ([API Compatibility](AGENTS.md#api-compatibility)).
- Reviews come from @elastic/ecosystem (see `.github/CODEOWNERS`).

## AI-assisted contributions

AI-assisted contributions are welcome and held to the same bar as any other. Read
[AI.md](AI.md) before opening a pull request that was written with the help of an AI tool, and
fill in the **Generative AI disclosure** section of the PR template.

The repository ships [Agent Skills](AGENTS.md#agent-skills) for Claude Code, GitHub Copilot and
Cursor. Run `review-pr` on your branch before asking for review.

## Releases

Maintainers follow the README [Release](README.md#release) section; see
[Releases](AGENTS.md#releases).
