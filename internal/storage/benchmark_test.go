// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package storage

import (
	"testing"

	"github.com/elastic/package-registry/internal/benchtest"
)

// TestSQLBenchmarksRun runs every SQL indexer benchmark once on a small index:
// CI doesn't run benchmarks, so this is what catches a broken one (see
// benchtest.RunBenchmarksOnce). Add new benchmarks of this package here.
func TestSQLBenchmarksRun(t *testing.T) {
	benchtest.RunBenchmarksOnce(t, "../../storage/testdata/search-index-all-small.json", defaultBenchmarkSearchIndexPath, map[string]func(*testing.B){
		"SQLInit":                          BenchmarkSQLInit,
		"SQLIndexerUpdateIndex":            BenchmarkSQLIndexerUpdateIndex,
		"SQLIndexerGet":                    BenchmarkSQLIndexerGet,
		"SQLIndexerGetStaticsAndArtifacts": BenchmarkSQLIndexerGetStaticsAndArtifacts,
	})
}
