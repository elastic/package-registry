// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package benchtest

import (
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// SearchIndexEnv names a search-index-all.json file for benchmarks to load
// instead of their default fixture, such as a copy of the production index
// (~16k packages).
const SearchIndexEnv = "EPR_BENCHMARK_INDEX"

// SearchIndexPath returns the file named by SearchIndexEnv, or defaultPath
// when the variable is unset. It fails tb if the file doesn't exist.
func SearchIndexPath(tb testing.TB, defaultPath string) string {
	tb.Helper()
	path, err := searchIndexPath(defaultPath)
	require.NoError(tb, err)
	return path
}

func searchIndexPath(defaultPath string) (string, error) {
	path := os.Getenv(SearchIndexEnv)
	if path == "" {
		path = defaultPath
	}
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("benchmark search index (%s can name another one): %w", SearchIndexEnv, err)
	}
	return path, nil
}
