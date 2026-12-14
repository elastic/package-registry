// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package storage

import (
	"encoding/json"
	"flag"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elastic/package-registry/internal/benchtest"
)

// TestBenchmarksLoadSearchIndexEnv checks that the indexer benchmarks load the
// search index named by EPR_BENCHMARK_INDEX, so a run against a production
// snapshot can't silently measure the default fixture instead.
func TestBenchmarksLoadSearchIndexEnv(t *testing.T) {
	const indexPath = "testdata/search-index-all-small.json"
	t.Setenv(benchtest.SearchIndexEnv, indexPath)
	setBenchtime(t, "1x")
	expected := countIndexPackages(t, indexPath)
	require.NotEqual(t, countIndexPackages(t, defaultBenchmarkSearchIndexPath), expected,
		"the index used here must differ from the default one")

	benchmarks := map[string]func(*testing.B){
		"Init":                                     BenchmarkInit,
		"IndexerUpdateIndex_Incremental":           BenchmarkIndexerUpdateIndex_Incremental,
		"IndexerUpdateIndex_FullReload":            BenchmarkIndexerUpdateIndex_FullReload,
		"IndexerUpdateIndex_IncrementalAllUpdated": BenchmarkIndexerUpdateIndex_IncrementalAllUpdated,
		"IndexerGet":                               BenchmarkIndexerGet,
	}
	for name, benchmark := range benchmarks {
		t.Run(name, func(t *testing.T) {
			result := testing.Benchmark(benchmark)

			require.Positive(t, result.N, "the benchmark failed")
			assert.Equal(t, float64(expected), result.Extra["packages"], "packages loaded by the benchmark")
		})
	}
}

// setBenchtime sets -test.benchtime for the duration of the test, so that
// testing.Benchmark runs each benchmark the given number of times.
func setBenchtime(t *testing.T, value string) {
	t.Helper()
	benchtime := flag.Lookup("test.benchtime")
	require.NotNil(t, benchtime)
	previous := benchtime.Value.String()
	require.NoError(t, benchtime.Value.Set(value))
	t.Cleanup(func() { _ = benchtime.Value.Set(previous) })
}

func countIndexPackages(t *testing.T, path string) int {
	t.Helper()
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	var index struct {
		Packages []json.RawMessage `json:"packages"`
	}
	require.NoError(t, json.Unmarshal(content, &index))
	return len(index.Packages)
}
