// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package benchtest

import (
	"encoding/json"
	"flag"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// SetBenchtime sets -test.benchtime for the duration of the test, so that
// testing.Benchmark runs benchmarks for that time or number of iterations
// (e.g. "1x").
func SetBenchtime(t *testing.T, value string) {
	t.Helper()
	benchtime := flag.Lookup("test.benchtime")
	require.NotNil(t, benchtime, "-test.benchtime flag not found")
	previous := benchtime.Value.String()
	require.NoError(t, benchtime.Value.Set(value))
	t.Cleanup(func() { _ = benchtime.Value.Set(previous) })
}

// CountIndexPackages returns the number of packages in the search index at
// path, a {"packages":[...]} document.
func CountIndexPackages(t *testing.T, path string) int {
	t.Helper()
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	var index struct {
		Packages []json.RawMessage `json:"packages"`
	}
	require.NoError(t, json.Unmarshal(content, &index))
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
