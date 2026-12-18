# Benchmarks

The Go benchmarks of the Package Registry measure how long, and how much memory, it takes to
load the package index, keep it up to date and build the API responses. By default they use
the small test fixtures, so they run in seconds. To get numbers that reflect production, run
them against a copy of the production index (see
[Running against the production index](#running-against-the-production-index)).

## Available benchmarks

| Package | Benchmarks | What they measure |
|---|---|---|
| `./storage` | `BenchmarkInit` | Initial load of the index by the storage indexer (in memory) |
| | `BenchmarkIndexerUpdateIndex_FullReload` | Full reload of the index when a new one is published |
| | `BenchmarkIndexerUpdateIndex_Incremental` | Incremental update with a delta of one added package |
| | `BenchmarkIndexerUpdateIndex_IncrementalAllUpdated` | Incremental update with a delta updating every package of the index |
| | `BenchmarkIndexerGet` | Package listings with common filters |
| | `BenchmarkIndexerGetFilters/<case>` | One package listing per case, with the filters Kibana sends (`kibana.version`, `agent.version`, `spec.min` and `spec.max`), alone and combined, so the cost of each filter can be compared |
| `./internal/storage` | `BenchmarkSQLInit` | Initial load of the index by the SQL storage indexer, into an empty database |
| | `BenchmarkSQLIndexerUpdateIndex` | Update of the database with a new index (the SQL storage indexer has no incremental updates) |
| | `BenchmarkSQLIndexerGet` | Package listings with common filters |
| | `BenchmarkSQLIndexerGetStaticsAndArtifacts` | Lookups of a single package, as done to serve static files and artifacts |
| `.` | `BenchmarkResponseOutput/<case>` | What the `/search`, `/categories` and package index handlers do after the indexer returns the packages: mostly encoding the response as JSON. One case per representative request |
| `./packages` | `BenchmarkInit`, `BenchmarkFilterApply`, `BenchmarkFilterApplyAllVersions`, `BenchmarkFilterApplyKibanaVersion`, `BenchmarkLegacyApply`, `BenchmarkNewPackage`, `BenchmarkNewZipPackage` | File system indexer, package filters and package parsing, with the packages in `testdata`. They don't use `EPR_BENCHMARK_INDEX` |

Run them with `go test`, skipping the tests with `-run '^$'`:

```bash
go test -run '^$' -bench . -benchmem ./storage ./internal/storage .
```

Use `-bench` to select benchmarks by name, for example
`-bench 'BenchmarkResponseOutput/search'`.

Besides the usual metrics, the benchmarks report:

- `packages`: the number of packages in the index they loaded. Check it to know which index
  a result was measured with.
- `MB/s`: in the benchmarks that process the whole index in every operation, the index size
  divided by the time. In `BenchmarkResponseOutput`, the size of the response built.

## Running against the production index

Set `EPR_BENCHMARK_INDEX` to the path of a `search-index-all.json` file. The benchmarks of
`./storage`, `./internal/storage` and `.` load it instead of their default fixture. See
[storage/testdata/CONTRIBUTING.md](../storage/testdata/CONTRIBUTING.md) for where to download
the production one (~740MB, ~16k packages). Keep it out of the repository.

```bash
export EPR_BENCHMARK_INDEX=/path/to/search-index-all.json
go test -run '^$' -bench 'BenchmarkInit$' -benchtime=1x -benchmem -timeout 60m ./storage
```

With the production index, every benchmark spends seconds in its setup (the index is loaded
first), and loading it takes ~10s with the storage indexer and ~25s with the SQL one. To keep
runs short:

- Use a fixed number of iterations with `-benchtime=<N>x`. With a duration (the default is
  `1s`), Go runs each benchmark several times with a growing number of iterations, repeating
  the setup every time.
- For the benchmarks that load or update the whole index, `-benchtime=1x` is enough: each
  iteration takes seconds.
- For the others, pick a number that gives a total of a few seconds, such as `-benchtime=2000x`
  for `BenchmarkIndexerUpdateIndex_Incremental`.
- Raise `-timeout`: the default `10m` is not enough to run all of them.

The benchmarks of `./storage`, `./internal/storage` and `.` serve the index from a fake GCS
server ([fake-gcs-server](https://github.com/fsouza/fake-gcs-server)) running in the same
process, and download it through the server's HTTP listener on a loopback port
(`ClientNoAuth` in `internal/storage`). The download is streamed, as from GCS in production,
but without TLS. Results measured before
[#2379](https://github.com/elastic/package-registry/pull/2379) used the fake server's
in-process client, which buffers every response whole before returning it: with the production
index, that added about 2 GiB to the `B/op` of every full load of the index, and between 1,670
and 2,050 to its `peak-heap-MB`. Don't compare those memory numbers with later ones.

## Heap metrics

Set `EPR_BENCHMARK_HEAP=true` to report, in the benchmarks that load or update the whole index:

- `peak-heap-MB`: the highest heap usage observed during an operation.
- `retained-heap-MB`: the heap still in use after the operation and a garbage collection.

Both are relative to the heap in use right before each operation, so the memory held by the
setup is not counted. Keep in mind that:

- Measuring forces garbage collections and samples the heap during every operation, which
  changes the timings. Measure time and memory in separate runs.
- `peak-heap-MB` includes garbage not collected yet, so it depends on how often the garbage
  collector runs, and this depends on the memory already in use. Compare it between runs of the
  same benchmark, not across benchmarks.
  For the same reason, a change that reduces the retained heap can lower the peak by less.
- Only the Go heap is measured. The memory SQLite allocates by itself is not included, which
  with the database files used by the benchmarks is mostly its page cache, a few MB.

The `HeapMeter` documentation in `internal/benchtest` has the details.

## Comparing two versions

Single benchmark runs are noisy, especially with the production index. To compare two versions
of the code, run both several times, alternating between them, and compare the results with
[benchstat](https://pkg.go.dev/golang.org/x/perf/cmd/benchstat):

```bash
git worktree add --detach /tmp/epr-base main   # the version to compare with

BENCH='.'
rm -f /tmp/base.txt /tmp/new.txt   # the loop appends to them
for i in 1 2 3 4 5 6; do
  (cd /tmp/epr-base && go test -run '^$' -bench "$BENCH" -benchtime=1x -benchmem -timeout 60m \
     ./storage ./internal/storage . | grep -E '^(Benchmark|goos|goarch|pkg|cpu)' >> /tmp/base.txt)
  go test -run '^$' -bench "$BENCH" -benchtime=1x -benchmem -timeout 60m \
     ./storage ./internal/storage . | grep -E '^(Benchmark|goos|goarch|pkg|cpu)' >> /tmp/new.txt
done

go run golang.org/x/perf/cmd/benchstat@latest /tmp/base.txt /tmp/new.txt
git worktree remove /tmp/epr-base
```

- Use the same Go toolchain on both sides (`GOTOOLCHAIN=<version>` if needed), unless the
  toolchain is what is being compared.
- Run them on an otherwise idle machine, with the same `EPR_BENCHMARK_INDEX` and
  `EPR_BENCHMARK_HEAP` on both sides. Give `EPR_BENCHMARK_INDEX` as an absolute path: the
  base side runs from the other worktree, and a relative path wouldn't name the same file.
- Check the `packages` metric is the same on both sides.
- Compare the benchmarks of the cases the change should not affect too, not only the ones it
  targets: a change that looks neutral can still slow them down.

## Profiling a benchmark

To find where the time and the allocations go, profile the benchmark that covers the code, with
the production index, one package at a time (`go test` doesn't write profiles for several
packages):

```bash
go test -run '^$' -bench 'BenchmarkResponseOutput/search/all' -benchtime=30x \
  -cpuprofile cpu.out -memprofile mem.out .
go tool pprof -top -focus=getSearchOutput cpu.out
go tool pprof -top -focus=getSearchOutput -sample_index=alloc_objects mem.out   # or alloc_space
```

- The profiles also cover the setup, which loads the index. `-focus` keeps only the samples
  under the code being measured, and a higher `-benchtime` gives it more samples.
- `inuse_space` shows what is still in use when the profile is written, at the end of the run
  and after the cleanup of the benchmarks, so it doesn't tell what the code under test keeps.
  For that, use `retained-heap-MB` ([Heap metrics](#heap-metrics)).

## Adding benchmarks

CI doesn't run benchmarks, only tests. To catch a broken benchmark, the tests
`TestBenchmarksRun` (`./storage`), `TestSQLBenchmarksRun` (`./internal/storage`) and
`TestResponseOutputCases` (`.`) run every benchmark, or every case of
`BenchmarkResponseOutput`, once on a small index. `TestIndexerGetFiltersCases` (`./storage`)
does the same for the cases of `BenchmarkIndexerGetFilters`, on its default index (the small
one doesn't match packages for most cases). When adding a benchmark:

- Add it to the test of its package, which runs them with `benchtest.RunBenchmarksOnce`.
  `RunBenchmarksOnce` can't check a benchmark with sub-benchmarks (`b.Run`):
  `testing.Benchmark` doesn't return their metrics, so the `packages` check fails. For those,
  write a test that runs every case once instead, like `TestResponseOutputCases` or
  `TestIndexerGetFiltersCases`.
- Load the index from `EPR_BENCHMARK_INDEX` when it makes sense (see
  `benchtest.SearchIndexPath`), and report the `packages` metric (`benchtest.ReportPackages`).
- Import `internal/benchtest` only from `_test.go` files: it must not end up in the registry
  binary, and a test checks it.

## Pitfalls

- In benchstat output, the rows of the `MB/s` metric (a `B/s` column, with units such as `Mi`)
  are a speed, not memory: higher is faster.
- `BenchmarkInit` exists in both `./storage` and `./packages`. When reading results from
  several packages, look at the `pkg:` line before each block.
- `-bench` splits its pattern on `/` before matching, one part per level of sub-benchmarks:
  `-bench 'A/x|B/y'` means `A` at the first level, `x|B` at the second and `y` at the third.
  Run such patterns separately.
