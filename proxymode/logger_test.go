// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package proxymode

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestZapLoggerAdapterFields(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	adapter := withZapLoggerAdapter(zap.New(core))

	// Same keys and values go-retryablehttp logs.
	adapter.Debug("performing request", "method", "GET", "url", "https://epr.elastic.co/search")
	adapter.Error("request failed", "error", errors.New("boom"), "method", "GET", "url", "https://epr.elastic.co/search")
	adapter.Debug("retrying request", "request", "GET https://epr.elastic.co/search (status: 503)", "timeout", time.Second, "remaining", 3)

	assert.Len(t, logs.All(), 3)

	performing := logs.FilterMessage("performing request").All()
	require.Len(t, performing, 1)
	fields := performing[0].ContextMap()
	assert.Equal(t, "GET", fields["http.request.method"])
	assert.Equal(t, "https://epr.elastic.co/search", fields["url.full"])

	retrying := logs.FilterMessage("retrying request").All()
	require.Len(t, retrying, 1)
	fields = retrying[0].ContextMap()
	assert.Contains(t, fields, "retryablehttp.request")
	assert.Contains(t, fields, "retryablehttp.timeout")
	assert.Contains(t, fields, "retryablehttp.remaining")
}

func TestKeysAndValuesAsZapFieldsMalformed(t *testing.T) {
	fields := keysAndValuesAsZapFields(42, "not a key", "url", "https://epr.elastic.co", "dangling")

	assert.Equal(t, []zap.Field{zap.Any("url.full", "https://epr.elastic.co")}, fields)
}
