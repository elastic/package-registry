// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSurrogateCacheHeaders(t *testing.T) {
	indexer := NewCombinedIndexer()
	defer indexer.Close(t.Context())

	handler, err := newSearchHandler(testLogger, indexer, 2*time.Minute)
	require.NoError(t, err)

	t.Run("successful search", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/search", nil))
		response := recorder.Result()
		defer response.Body.Close()
		assert.Equal(t, http.StatusOK, response.StatusCode)
		assert.Equal(t, []string{"max-age=120", "public"}, response.Header.Values("Cache-Control"))
		assert.Equal(t, "max-age=120, stale-if-error=86400", response.Header.Get("Surrogate-Control"))
	})

	t.Run("immediately stale search", func(t *testing.T) {
		handler, err := newSearchHandler(testLogger, indexer, 100*time.Millisecond)
		require.NoError(t, err)

		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/search", nil))
		response := recorder.Result()
		defer response.Body.Close()
		assert.Equal(t, http.StatusOK, response.StatusCode)
		assert.Equal(t, []string{"max-age=0", "public"}, response.Header.Values("Cache-Control"))
		assert.Empty(t, response.Header.Get("Surrogate-Control"))
	})

	t.Run("invalid search", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/search?prerelease=invalid", nil))
		response := recorder.Result()
		defer response.Body.Close()
		assert.Equal(t, http.StatusBadRequest, response.StatusCode)
		assert.Equal(t, []string{"max-age=0", "private, no-store"}, response.Header.Values("Cache-Control"))
		assert.Empty(t, response.Header.Get("Surrogate-Control"))
	})
}
