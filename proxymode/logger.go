// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package proxymode

import (
	"github.com/hashicorp/go-retryablehttp"
	"go.uber.org/zap"
)

type zapLoggerAdapter struct {
	target *zap.Logger
}

var _ retryablehttp.LeveledLogger = new(zapLoggerAdapter)

func withZapLoggerAdapter(target *zap.Logger) retryablehttp.LeveledLogger {
	return &zapLoggerAdapter{
		target: target,
	}
}

func (a zapLoggerAdapter) Error(msg string, keysAndValues ...interface{}) {
	a.target.Error(msg, keysAndValuesAsZapFields(keysAndValues...)...)
}

func (a zapLoggerAdapter) Info(msg string, keysAndValues ...interface{}) {
	a.target.Info(msg, keysAndValuesAsZapFields(keysAndValues...)...)
}

func (a zapLoggerAdapter) Debug(msg string, keysAndValues ...interface{}) {
	a.target.Debug(msg, keysAndValuesAsZapFields(keysAndValues...)...)
}

func (a zapLoggerAdapter) Warn(msg string, keysAndValues ...interface{}) {
	a.target.Warn(msg, keysAndValuesAsZapFields(keysAndValues...)...)
}

// retryableHTTPKeys maps the keys go-retryablehttp logs to ECS fields. Any other key is
// prefixed with "retryablehttp." so it can't clash with a field mapped as an object.
var retryableHTTPKeys = map[string]string{
	"error":  "error",
	"method": "http.request.method",
	"url":    "url.full",
}

// keysAndValuesAsZapFields function transforms the LeveledLogger arguments to the zap.Logger interface.
func keysAndValuesAsZapFields(keysAndValues ...interface{}) []zap.Field {
	fields := make([]zap.Field, 0, len(keysAndValues)/2)
	for i := 0; i+1 < len(keysAndValues); i += 2 {
		key, ok := keysAndValues[i].(string)
		if !ok {
			continue // something is wrong with the key, string expected
		}
		if ecsKey, found := retryableHTTPKeys[key]; found {
			key = ecsKey
		} else {
			key = "retryablehttp." + key
		}
		fields = append(fields, zap.Any(key, keysAndValues[i+1]))
	}
	return fields
}
