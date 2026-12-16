// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package benchtest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchIndexPath_DefaultWhenUnset(t *testing.T) {
	defaultPath := writeFile(t, "default.json")
	t.Setenv(SearchIndexEnv, "")

	path, err := searchIndexPath(defaultPath)

	require.NoError(t, err)
	assert.Equal(t, defaultPath, path)
}

func TestSearchIndexPath_FromEnv(t *testing.T) {
	defaultPath := writeFile(t, "default.json")
	envPath := writeFile(t, "production.json")
	t.Setenv(SearchIndexEnv, envPath)

	path, err := searchIndexPath(defaultPath)

	require.NoError(t, err)
	assert.Equal(t, envPath, path)
}

func TestSearchIndexPath_MissingEnvFile(t *testing.T) {
	defaultPath := writeFile(t, "default.json")
	missing := filepath.Join(t.TempDir(), "missing.json")
	t.Setenv(SearchIndexEnv, missing)

	_, err := searchIndexPath(defaultPath)

	require.Error(t, err)
	assert.Contains(t, err.Error(), SearchIndexEnv)
	assert.Contains(t, err.Error(), missing)
}

func TestSearchIndexPath_MissingDefaultFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.json")
	t.Setenv(SearchIndexEnv, "")

	_, err := searchIndexPath(missing)

	require.Error(t, err)
	assert.Contains(t, err.Error(), SearchIndexEnv)
	assert.Contains(t, err.Error(), missing)
}

func writeFile(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(`{"packages":[]}`), 0o644))
	return path
}
