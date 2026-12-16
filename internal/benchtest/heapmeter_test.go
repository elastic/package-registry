// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package benchtest

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func runHeapMeterBenchmark(allocBytes int) testing.BenchmarkResult {
	return testing.Benchmark(func(b *testing.B) {
		heap := NewHeapMeter(b)
		for i := 0; i < b.N; i++ {
			heap.Measure(func() any {
				buf := make([]byte, allocBytes)
				for j := range buf {
					buf[j] = byte(j)
				}
				return buf
			})
		}
		heap.Report()
	})
}

func TestHeapMeter_Enabled(t *testing.T) {
	t.Setenv(HeapMeterEnv, "true")
	setBenchtime(t, "1x")
	const allocBytes = 32 << 20

	result := runHeapMeterBenchmark(allocBytes)

	// The buffer is returned by op, so it is still live both at the peak and
	// when the retained heap is read.
	assert.GreaterOrEqual(t, result.Extra["peak-heap-MB"], 32.0)
	assert.GreaterOrEqual(t, result.Extra["retained-heap-MB"], 32.0)
}

func TestHeapMeter_DisabledByDefault(t *testing.T) {
	t.Setenv(HeapMeterEnv, "")
	setBenchtime(t, "1x")

	result := runHeapMeterBenchmark(1 << 20)

	assert.NotContains(t, result.Extra, "peak-heap-MB")
	assert.NotContains(t, result.Extra, "retained-heap-MB")
}

func TestHeapMeter_ExplicitlyDisabled(t *testing.T) {
	t.Setenv(HeapMeterEnv, "false")
	setBenchtime(t, "1x")

	result := runHeapMeterBenchmark(1 << 20)

	assert.NotContains(t, result.Extra, "peak-heap-MB")
}
