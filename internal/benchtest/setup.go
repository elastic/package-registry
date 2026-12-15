// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package benchtest

import (
	"encoding/json"
	"flag"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// RunBenchmarksOnce runs every benchmark once with SearchIndexEnv set to
// indexPath, a small index that must differ from defaultPath, and checks that
// each one succeeds and reports, as its "packages" metric, the number of
// packages in that index. CI doesn't run benchmarks, so this is what catches a
// broken one, or one that measures its default index instead of the one named
// by SearchIndexEnv. benchmarks maps the name of each benchmark, without its
// Benchmark prefix, to its function.
func RunBenchmarksOnce(t *testing.T, indexPath, defaultPath string, benchmarks map[string]func(*testing.B)) {
	t.Helper()
	t.Setenv(SearchIndexEnv, indexPath)
	setBenchtime(t, "1x")
	expected := countIndexPackages(t, indexPath)
	require.NotEqual(t, countIndexPackages(t, defaultPath), expected,
		"the index used here must differ from the default one")

	for name, benchmark := range benchmarks {
		t.Run(name, func(t *testing.T) {
			result := testing.Benchmark(benchmark)

			// testing.Benchmark discards the output of the benchmark, so the
			// reason it failed is lost: say how to see it.
			require.Positive(t, result.N,
				"the benchmark failed; to see why, rerun it in this package's directory with: %s=%s go test -run '^$' -bench '^Benchmark%s$' -benchtime=1x .",
				SearchIndexEnv, indexPath, name)
			assert.Equal(t, float64(expected), result.Extra["packages"], "packages loaded by the benchmark")
		})
	}
}

// setBenchtime sets -test.benchtime for the duration of the test, so that
// testing.Benchmark runs benchmarks for that time or number of iterations
// (e.g. "1x").
func setBenchtime(t *testing.T, value string) {
	t.Helper()
	benchtime := flag.Lookup("test.benchtime")
	require.NotNil(t, benchtime, "-test.benchtime flag not found")
	previous := benchtime.Value.String()
	require.NoError(t, benchtime.Value.Set(value))
	t.Cleanup(func() { _ = benchtime.Value.Set(previous) })
}

// countIndexPackages returns the number of packages in the search index at
// path, a {"packages":[...]} document.
func countIndexPackages(tb testing.TB, path string) int {
	tb.Helper()
	content, err := os.ReadFile(path)
	require.NoError(tb, err)
	var index struct {
		Packages []json.RawMessage `json:"packages"`
	}
	require.NoError(tb, json.Unmarshal(content, &index))
	return len(index.Packages)
}

// ReportIndexBytes reports the size of the search index at path as the bytes
// processed per operation (MB/s). Use it only in benchmarks that process the
// whole index in every operation.
func ReportIndexBytes(b *testing.B, path string) {
	b.Helper()
	info, err := os.Stat(path)
	require.NoError(b, err)
	b.SetBytes(info.Size())
}

// ReportPackages reports the number of packages in the index loaded by the
// benchmark as the "packages" metric, so results show which index they were
// measured with. Call it after b.ResetTimer, which deletes the metrics
// reported before it.
func ReportPackages(b *testing.B, loaded int) {
	b.ReportMetric(float64(loaded), "packages")
}
