// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package benchtest

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetBenchtime(t *testing.T) {
	benchtime := flag.Lookup("test.benchtime")
	require.NotNil(t, benchtime)
	previous := benchtime.Value.String()

	t.Run("set", func(t *testing.T) {
		setBenchtime(t, "1x")

		assert.Equal(t, "1x", benchtime.Value.String())
		result := testing.Benchmark(func(b *testing.B) {
			for i := 0; i < b.N; i++ {
			}
		})
		assert.Equal(t, 1, result.N)
	})

	assert.Equal(t, previous, benchtime.Value.String(), "restored after the test")
}

func TestCountIndexPackages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.json")
	content := `{"packages":[{"package_manifest":{"name":"a"}},{"package_manifest":{"name":"b"}}]}`
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))

	assert.Equal(t, 2, countIndexPackages(t, path))
}

func TestReportIndexBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.json")
	require.NoError(t, os.WriteFile(path, make([]byte, 1234), 0o644))
	setBenchtime(t, "1x")

	result := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
		}
		ReportIndexBytes(b, path)
	})

	assert.Equal(t, int64(1234), result.Bytes)
}

func TestReportPackages(t *testing.T) {
	setBenchtime(t, "1x")

	result := testing.Benchmark(func(b *testing.B) {
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
		}
		ReportPackages(b, 42)
	})

	assert.Equal(t, 42.0, result.Extra["packages"])
}

func TestRunBenchmarksOnce(t *testing.T) {
	dir := t.TempDir()
	indexPath := filepath.Join(dir, "small.json")
	require.NoError(t, os.WriteFile(indexPath, []byte(`{"packages":[{"package_manifest":{"name":"a"}}]}`), 0o644))
	defaultPath := filepath.Join(dir, "default.json")
	require.NoError(t, os.WriteFile(defaultPath, []byte(`{"packages":[]}`), 0o644))

	runs := 0
	RunBenchmarksOnce(t, indexPath, defaultPath, map[string]func(*testing.B){
		"reports the packages of the index": func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				runs++
			}
			ReportPackages(b, countIndexPackages(b, SearchIndexPath(b, defaultPath)))
		},
	})

	assert.Equal(t, 1, runs, "the benchmark runs once")
}
