// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package storage

import (
	"testing"

	"github.com/elastic/package-registry/internal/benchtest"
)

// TestBenchmarksRun runs every indexer benchmark once on a small index: CI doesn't
// run benchmarks, so this is what catches a broken one (see
// benchtest.RunBenchmarksOnce). Add new benchmarks of this package here.
func TestBenchmarksRun(t *testing.T) {
	benchtest.RunBenchmarksOnce(t, "testdata/search-index-all-small.json", defaultBenchmarkSearchIndexPath, map[string]func(*testing.B){
		"Init":                                     BenchmarkInit,
		"IndexerUpdateIndex_Incremental":           BenchmarkIndexerUpdateIndex_Incremental,
		"IndexerUpdateIndex_FullReload":            BenchmarkIndexerUpdateIndex_FullReload,
		"IndexerUpdateIndex_IncrementalAllUpdated": BenchmarkIndexerUpdateIndex_IncrementalAllUpdated,
		"IndexerGet":                               BenchmarkIndexerGet,
	})
}
