// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package storage

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elastic/package-registry/internal/benchtest"
)

// TestBenchmarksRun runs every indexer benchmark once on a small index. CI
// doesn't run benchmarks, so this is what catches a broken one. It also checks
// that they load the search index named by EPR_BENCHMARK_INDEX, so a run
// against a production snapshot can't silently measure the default fixture
// instead. Add new benchmarks of this package here.
func TestBenchmarksRun(t *testing.T) {
	const indexPath = "testdata/search-index-all-small.json"
	t.Setenv(benchtest.SearchIndexEnv, indexPath)
	benchtest.SetBenchtime(t, "1x")
	expected := benchtest.CountIndexPackages(t, indexPath)
	require.NotEqual(t, benchtest.CountIndexPackages(t, defaultBenchmarkSearchIndexPath), expected,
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
