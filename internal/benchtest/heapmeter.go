// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

// Package benchtest provides helpers for benchmarks.
//
// Import it only from _test.go files: it depends on the testing package, which
// must not be linked into the registry binary. TestNotInProductionBinary checks
// this.
package benchtest

import (
	"os"
	"runtime"
	"runtime/metrics"
	"strconv"
	"sync"
	"testing"
	"time"
)

// HeapMeterEnv enables HeapMeter when set to a true value accepted by
// strconv.ParseBool, such as "true" or "1". It is off by default because
// measuring changes the conditions being timed: see HeapMeter.Measure.
const HeapMeterEnv = "EPR_BENCHMARK_HEAP"

// heapObjectsMetric is the memory occupied by heap objects, live or not yet
// swept. Reading it through runtime/metrics doesn't stop the world.
const heapObjectsMetric = "/memory/classes/heap/objects:bytes"

// heapSampleInterval is how often the heap is sampled to find its peak.
const heapSampleInterval = time.Millisecond

// HeapMeter measures the heap used by the operations of a benchmark, reported
// as the average, per operation, of:
//   - peak-heap-MB: the highest heap usage observed during the operation.
//   - retained-heap-MB: the live heap left after the operation and a GC.
//
// Both are relative to the live heap right before the operation, so memory
// held by the benchmark setup (e.g. the fake GCS server) or left by earlier
// benchmarks in the same process isn't counted.
//
// peak-heap-MB includes garbage not yet collected, so it depends on GC pacing:
// a larger live heap before the operation (the setup above, or an index kept
// alive during a reload) delays the next GC and raises the peak. Compare it
// between runs of the same benchmark (e.g. before and after a change), not
// across benchmarks. It's the metric closest to what the process needs to
// avoid running out of memory. If the memory actually needed is ever of
// interest, the maximum of /gc/heap/live:bytes sampled during the operation
// (the live heap marked by the last GC) is much less sensitive to pacing.
//
// Only the Go heap is measured: memory allocated outside it, such as by
// SQLite through modernc.org/libc, isn't included. With file databases, as
// in the SQL indexer benchmarks and in production, that's mostly SQLite's
// page cache, a few MB.
//
// It only measures when HeapMeterEnv is set; otherwise Measure just runs the
// operation and Report adds nothing.
type HeapMeter struct {
	b        *testing.B
	enabled  bool
	ops      int
	peak     float64
	retained float64
}

// NewHeapMeter returns a HeapMeter for b, enabled if HeapMeterEnv is set to a
// true value. It fails the benchmark if HeapMeterEnv has an invalid value.
func NewHeapMeter(b *testing.B) *HeapMeter {
	b.Helper()
	enabled := false
	if value := os.Getenv(HeapMeterEnv); value != "" {
		var err error
		enabled, err = strconv.ParseBool(value)
		if err != nil {
			b.Fatalf("invalid %s value %q: %v", HeapMeterEnv, value, err)
		}
	}
	return &HeapMeter{b: b, enabled: enabled}
}

// Measure runs op with the benchmark timer running, and records its heap
// usage. The GCs and sampling setup around op are excluded from the timer, but
// starting each op from a freshly collected heap, with a sampling goroutine
// running alongside it, still affects its timing.
//
// op returns the value whose memory should count as retained (e.g. the
// indexer). It's kept alive until the retained heap is read; otherwise the
// GC could free it as soon as op returns, if nothing else uses it later.
func (m *HeapMeter) Measure(op func() any) {
	if !m.enabled {
		op()
		return
	}

	m.b.StopTimer()
	// Two GCs: objects with finalizers (e.g. connections and files of an
	// earlier benchmark run's fake server) are only freed by the GC after the
	// one that queued their finalizers. With a single GC they would still be
	// in the baseline and be freed during op, making retained negative.
	runtime.GC()
	runtime.GC()
	base := readHeapObjects()

	var (
		peak uint64
		wg   sync.WaitGroup
		stop = make(chan struct{})
	)
	wg.Go(func() {
		ticker := time.NewTicker(heapSampleInterval)
		defer ticker.Stop()
		for {
			peak = max(peak, readHeapObjects())
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
		}
	})

	m.b.StartTimer()
	result := op()
	m.b.StopTimer()

	close(stop)
	wg.Wait()
	peak = max(peak, readHeapObjects())
	runtime.GC()
	retained := readHeapObjects()
	runtime.KeepAlive(result)

	m.ops++
	m.peak += float64(peak) - float64(base)
	m.retained += float64(retained) - float64(base)
	m.b.StartTimer()
}

// Report adds the averaged heap metrics to the benchmark results.
func (m *HeapMeter) Report() {
	if m.ops == 0 {
		return
	}
	const mb = 1 << 20
	m.b.ReportMetric(m.peak/float64(m.ops)/mb, "peak-heap-MB")
	m.b.ReportMetric(m.retained/float64(m.ops)/mb, "retained-heap-MB")
}

func readHeapObjects() uint64 {
	sample := []metrics.Sample{{Name: heapObjectsMetric}}
	metrics.Read(sample)
	return sample[0].Value.Uint64()
}
