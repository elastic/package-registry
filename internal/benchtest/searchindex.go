// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package benchtest

import (
	"fmt"
	"os"
)

// SearchIndexEnv names a search-index-all.json file for benchmarks to load
// instead of their default fixture, such as a copy of the production index
// (~16k packages).
const SearchIndexEnv = "EPR_BENCHMARK_INDEX"

// SearchIndexPath returns the file named by SearchIndexEnv, or defaultPath
// when the variable is unset. It returns an error if the file doesn't exist.
func SearchIndexPath(defaultPath string) (string, error) {
	path := os.Getenv(SearchIndexEnv)
	if path == "" {
		if _, err := os.Stat(defaultPath); err != nil {
			return "", fmt.Errorf("default benchmark search index: %w", err)
		}
		return defaultPath, nil
	}
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("search index named by %s: %w", SearchIndexEnv, err)
	}
	return path, nil
}
