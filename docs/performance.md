# Performance at production scale

The Package Registry serves every published version of every package. Code that looks cheap
with the test packages runs thousands of times per request in production, and data added to a
package is kept for every version. The rules are in
[AGENTS.md, Operational Concerns](../AGENTS.md#operational-concerns); running the benchmarks is in
[benchmarks.md](benchmarks.md).

## How production uses memory and CPU

The figures below come from copies of the production index that had about 16k package versions.
The index grows with every release, and so does every cost below that is paid per version: take
the figures as a lower bound, and for current ones run the benchmarks against a fresh copy of the
index ([Running against the production index](benchmarks.md#running-against-the-production-index)).

- **Every version is in memory.** Production uses the storage indexer
  ([storage_indexers.md](storage_indexers.md)). It decodes the whole `search-index-all.json`
  as a stream (`internal/storage/index.go`) into a list of `*packages.Package` and keeps it:
  about 1.2 GiB of Go heap, more than the size of the JSON file (`retained-heap-MB` of
  `BenchmarkInit` with `EPR_BENCHMARK_HEAP=true`). Loading it takes about 10 seconds.
- **A reload holds two indexes.** When a new index is published, `fullSync`
  (`storage/indexer.go`) downloads and decodes it while the old one keeps serving requests,
  then swaps them. Until the swap, both indexes are live, plus the garbage of decoding.
  Production doesn't set `GOGC` or `GOMEMLIMIT`, so Go's default `GOGC=100` applies: the
  garbage collector lets the heap grow to about twice the live heap before collecting. The
  memory limit of the container has to fit that peak, not the index at rest.
- **Incremental updates walk every version too.** With `-feature-incremental-updates`
  (technical preview, storage indexer only), the first load is a full one, and then the storage
  indexer downloads only the changes of each new index. Unchanged packages are kept as they
  are, so an update doesn't hold a second copy of the index. But `applyDelta`
  (`storage/indexer.go`) still walks every version to build the new list, and it runs while
  holding the lock that requests wait for: work done there for each version delays every request
  during the update. For example, `BenchmarkIndexerUpdateIndex_Incremental` adds a single package
  to an index of about 16k versions, and that update makes about 17k allocations: roughly one
  for every version in the index, not one for the package added. When a delta can't be loaded,
  the indexer loads the full index for that update instead, with the costs of a reload.
- **Every request walks every version.** `/search` and `/categories` call `Indexer.Get` with a
  `packages.Filter`. `Filter.Apply` loops over the full list, checks each filter on every
  version, and keeps the latest version of each package unless the request has `all=true`.
  `/search` then sorts the result (`getSearchOutput` in `search.go`).
- **Responses are built whole in memory.** `util.MarshalJSONPretty` encodes the response into a
  buffer before it is written. A `/search?all=true` response is about 38 MB, and building it
  allocates about 260 MiB (`BenchmarkResponseOutput/search/all`). This is a known cost, not
  fixed yet.

This shows up as latency for Kibana and Fleet, which call `/search` and `/categories` all the
time, as CPU and garbage collection work under load, and as memory that the container must have
during reloads.

## Patterns

Each pattern comes from a change measured on that index: unless noted, the numbers are the
medians of 6 alternating rounds compared with benchstat, and the pull requests have the details.

These patterns matter on the hot paths: code that runs for every version in a request (filters,
sorting, building responses) or for every version while loading the index (decoding,
`setRuntimeFields`). Elsewhere, write the clearest code.

They are not rules to apply everywhere. Each one paid off because of something specific to its
case: versions already parsed when loading, spec versions without a pre-release, few distinct
constraints shared by many versions, a helper too large to inline. Check that the same holds in
your case, and measure before and after: a pattern that doesn't pay off only makes the code
harder to read.

### Parse once when loading, reuse in requests

Before [#2371](https://github.com/elastic/package-registry/pull/2371), sorting the packages of a
`/search` response parsed both versions on every comparison:

```go
// Before: every comparison parses two versions.
func (p Packages) Less(i, j int) bool {
	// ...
	iSemVer, iErr := semver.NewVersion(p[i].Version)
	jSemVer, jErr := semver.NewVersion(p[j].Version)
	// ...
}
```

Every loaded package already has its version parsed, so the comparison reuses it:

```go
// After: compare the versions parsed when the package was loaded.
if iSemVer, jSemVer := p[i].versionSemVer, p[j].versionSemVer; iSemVer != nil && jSemVer != nil {
	return iSemVer.LessThan(jSemVer)
}
```

A sort makes O(n log n) comparisons, so with `all=true` the parsing dominated: the
`/search?all=true` response went from 601,746 to 4,074 allocations, and its time dropped by 22%.

`Package.setRuntimeFields` (`packages/package.go`) parses the version, the spec version and the
Kibana and agent constraints of a package. It runs in every indexer: the file system indexers
when they read a package, and the storage and SQL storage indexers and proxy mode when they
decode one from JSON. A value parsed there is available everywhere. Look for parsing
(`semver.NewVersion`, `semver.NewConstraint`, `regexp.Compile`, `time.Parse`, ...) inside
comparators, filters and loops over packages.

### Compare values directly when it gives the same result, and say why

Before [#2373](https://github.com/elastic/package-registry/pull/2373), the `spec.min` and
`spec.max` filters built and parsed a constraint for every package on every request:

```go
// Before (simplified): a new constraint for every package.
constraint, err := semver.NewConstraint(">=" + specMin.String() + ",<=" + specMax.String())
// ...
return constraint.Check(p.specMajorMinorSemVer), nil
```

```go
// After: plain comparisons, with a comment that explains why they are equivalent.
// specMajorMinorSemVer is always <major>.<minor>.0, without prerelease, so the
// constraint rules for prereleases never apply.
if specMin != nil && p.specMajorMinorSemVer.LessThan(specMin) {
	return false, nil
}
if specMax != nil && p.specMajorMinorSemVer.GreaterThan(specMax) {
	return false, nil
}
return true, nil
```

A request with spec filters went from 123 ms to 1 ms in `Indexer.Get`, and from 473k to 72
allocations.

A comparison is only equivalent when the values allow it. A Masterminds constraint excludes
versions with a pre-release unless the constraint has one too, and partial or wildcard
constraints (`1.x`, `^`, `~`) follow range rules. Kibana and agent conditions are real ranges
(`^8.13.0 || ^9.0.0`), and requests may carry pre-release versions (`9.2.0-SNAPSHOT`), so they
keep using `Constraints.Check`. Write down the reason in a comment where the comparison is made.

### Know what the failing case costs

`Constraints.Check` returns a bool, but in `github.com/Masterminds/semver/v3` every branch of the
constraint that doesn't match builds an error with `fmt.Errorf`, and `Check` throws it away. A
throwaway micro-benchmark (not part of the repository) of both outcomes shows the difference:

```go
func BenchmarkConstraintCheck(b *testing.B) {
	c, _ := semver.NewConstraint("^8.13.0 || ^9.0.0")
	for _, v := range []string{"8.15.0", "9.2.0", "7.17.0"} {
		version := semver.MustParse(v)
		b.Run(v, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				c.Check(version)
			}
		})
	}
}
```

`8.15.0` matches the first branch: about 30 ns and no allocations. `9.2.0` fails the first
branch: about 0.5 µs and 6 allocations. `7.17.0` fails both: about 1 µs and 12 allocations,
some 30–40 times the first case (go1.26, v3.5.0). A filter that rejects most versions makes its
failing path the common one: most versions in the index fail a recent `kibana.version`. In the
registry, `BenchmarkFilterApplyKibanaVersion` (`./packages`) shows the effect: about 21k
allocations before #2375 and about 440 after. Before assuming that a call is cheap because of
what it returns, measure it with the inputs that production sends.

### Remember results per request, by distinct value

Many versions share the same Kibana constraint: in the index measured for #2375, about 16k
package versions had only about 218 distinct ones. Since
[#2375](https://github.com/elastic/package-registry/pull/2375), `Filter.Apply` and
`Filter.legacyApply` check each distinct constraint once per request:

```go
// Created in Filter.Apply for one request.
type kibanaVersionChecks struct {
	version *semver.Version
	results map[string]bool // by constraint string
}

func (c *kibanaVersionChecks) check(p *Package) bool {
	constraint, found := p.kibanaConstraint()
	// ... (packages without a constraint are checked directly)
	if result, found := c.results[constraint]; found {
		return result
	}
	// ... (the map is created on the first miss)
	result := p.HasKibanaVersion(c.version)
	c.results[constraint] = result
	return result
}
```

Filtering by `kibana.version` became 89–95% faster, with about 98% fewer allocations, in
`Indexer.Get` (`BenchmarkIndexerGetFilters`) and in `Filter.Apply`
(`BenchmarkFilterApplyKibanaVersion`). Sorting and encoding the response come on top. What makes
it safe:

- **The key decides the result.** The same constraint string and the same Kibana version always
  give the same answer. `kibanaConstraint` documents that this relies on the parsed constraint
  always coming from `Version`.
- **It lives for one call to `Filter.Apply`.** It is a local variable there (and in
  `legacyApply`), not a global and not a field of `Filter`, so it is gone when the request has
  been filtered; each indexer filters its own packages with its own map. The version comes from
  the request, so a longer-lived cache would grow with every version that clients send, and
  would need locking.
- **It is created lazily**, so requests without the filter don't pay for the map.

### Keep the common case cheap at the call site

`check` is too large for the compiler to inline, so calling it costs a function call for every
version, even when the request has no `kibana.version`. The call site checks first:

```go
// Check f.KibanaVersion here too, not only in check: check can't be
// inlined, and calling it for every package slows down the requests
// without kibana.version.
if f.KibanaVersion != nil && !kibanaChecks.check(p) {
	continue
}
```

Without that guard, requests without `kibana.version` were measurably slower. To see whether a
function is inlined, and its cost against the inlining budget:

```bash
go build -gcflags='-m -m' ./packages 2>&1 | grep 'kibanaVersionChecks).check'
```

### Lock the allocations in with a test

CI doesn't run benchmarks, so a later change could bring back allocations per package without
anyone noticing. `TestFilterApplyKibanaVersionAllocations` (`packages/packages_test.go`) measures
the allocations of filtering N and 2N packages that share a constraint, and fails if they grow
with the number of packages:

```go
allocs := func(pkgs Packages) float64 {
	return testing.AllocsPerRun(10, func() {
		_, _ = filter.Apply(t.Context(), pkgs)
	})
}
few := allocs(sharingConstraint(1000))
many := allocs(sharingConstraint(2000))
assert.InDelta(t, few, many, 10, "allocations must not grow with the packages sharing a constraint")
```

Before the change it failed with about 6,000 against 12,000 allocations. Pair it with a test that
the results don't change: `TestFilterApplyKibanaVersionSameResult` compares the filter with a
check of every package, for several versions and for every way of filtering.

## Working on a change that affects performance

1. **Measure first.** Profile the benchmark that covers the path, with the production index
   ([Profiling a benchmark](benchmarks.md#profiling-a-benchmark)). The default fixtures hide
   costs per version: `search/all` makes about 11k allocations with them and about 600k with the
   production index (before #2371).
2. **Keep the behaviour identical.** Add tests that compare the new code with the old behaviour,
   and check that responses stay byte-identical in every indexer
   ([Indexer Parity](../AGENTS.md#indexer-parity)); for filters, sorting or encoding, also with
   a running registry (below).
3. **Keep the change small and explain it where it happens.** A comment at the hot spot saying
   why the code is written that way keeps the next change from undoing it.
4. **Compare before and after**, unaffected cases included
   ([Comparing two versions](benchmarks.md#comparing-two-versions)): in #2375, a cleanup that
   looked neutral slowed down the requests without `kibana.version`.

## Checking responses with a running registry

Compare the responses of the versions before and after the change, served from the same copy of
the production index. Start the fake GCS server with the index and the registry with the storage
indexer as described in [storage_indexers.md](storage_indexers.md#how-to-test-storage-indexers),
and:

- Serve only the packages of the index: the default `config.yml` also serves the packages in
  `testdata/`. Pass `-c` a config file with `package_paths: []`.
- Start `dev/launch_epr_service_storage_indexer.sh` from the worktree of each version, one
  version at a time (each one holds the whole index in memory), and save its responses to files.
- Compare the files byte for byte (`cmp`). Cover the parameters the change touches, alone and
  combined: `all`, `prerelease`, `experimental`, `kibana.version` (with and without a
  pre-release), `agent.version`, `spec.min` and `spec.max`, plus `/categories` and
  `/package/<name>/<version>/`.

## Review checklist

For a change to loading, updating, filtering, sorting or encoding packages:

- [ ] Which paths does it touch: loading the index, applying incremental updates, filtering,
      sorting, or building responses?
- [ ] Does it add work for every version: parsing, allocating, building strings or errors?
      Could it run once when loading, or once per distinct value?
- [ ] Does it keep new data for every version?
- [ ] What does the failing case of each check cost?
- [ ] Does it follow the [Resource use](../AGENTS.md#operational-concerns) and
      [Indexer Parity](../AGENTS.md#indexer-parity) rules?
