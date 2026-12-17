// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/fsouza/fake-gcs-server/fakestorage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/elastic/package-registry/internal/benchtest"
	internalStorage "github.com/elastic/package-registry/internal/storage"
	"github.com/elastic/package-registry/internal/util"
	"github.com/elastic/package-registry/packages"
)

// defaultBenchmarkSearchIndexPath is the search index the benchmarks use
// unless EPR_BENCHMARK_INDEX names another one (see benchtest.SearchIndexPath).
const defaultBenchmarkSearchIndexPath = "testdata/search-index-all-full.json"

func TestInit(t *testing.T) {
	// given
	fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-full.json")
	defer fs.Stop()

	indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), FakeIndexerOptions)
	defer indexer.Close(t.Context())

	// when
	err := indexer.Init(t.Context())

	// then
	require.NoError(t, err)
}

// BenchmarkInit measures the initial load of the benchmark search index (see
// defaultBenchmarkSearchIndexPath).
// Set EPR_BENCHMARK_HEAP=true to also report heap metrics (see benchtest.HeapMeter).
func BenchmarkInit(b *testing.B) {
	// given
	indexPath := benchtest.SearchIndexPath(b, defaultBenchmarkSearchIndexPath)
	fs := internalStorage.PrepareFakeServer(b, indexPath)
	defer fs.Stop()
	storageClient := internalStorage.ClientNoAuth(fs)

	logger := util.NewTestLoggerLevel(zapcore.FatalLevel)
	heap := benchtest.NewHeapMeter(b)
	var loaded int
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var indexer *Indexer
		heap.Measure(func() any {
			indexer = NewIndexer(logger, storageClient, FakeIndexerOptions)
			err := indexer.Init(b.Context())
			require.NoError(b, err)
			return indexer
		})

		b.StopTimer()
		// Every iteration loads the same index, so counting once is enough.
		if i == 0 {
			loaded = len(indexer.packageList)
		}
		require.NoError(b, indexer.Close(b.Context()))
		b.StartTimer()
	}
	heap.Report()
	benchtest.ReportIndexBytes(b, indexPath)
	benchtest.ReportPackages(b, loaded)
}

// BenchmarkIndexerUpdateIndex_Incremental measures the cost of applying a small
// delta (1 package added) against a large in-memory index (defaultBenchmarkSearchIndexPath,
// search-index-all-full.json with ~1139 packages unless EPR_BENCHMARK_INDEX names
// another one). Compare directly with BenchmarkIndexerUpdateIndex_FullReload, which
// does a full reload of the same index every poll cycle.
//
// The delta server is set up once at revision "2" (lexicographically > "1", the
// initial revision from PrepareFakeServer). Each iteration resets the indexer cursor
// to "1" so updateIndex always sees a real "1"→"2" incremental transition, measuring
// only the steady-state cost: GCS cursor list + delta read + applyDelta.
func BenchmarkIndexerUpdateIndex_Incremental(b *testing.B) {
	// given
	fs := internalStorage.PrepareFakeServer(b, benchtest.SearchIndexPath(b, defaultBenchmarkSearchIndexPath))
	defer func() { fs.Stop() }()

	deltaContent, err := os.ReadFile("testdata/search-index-delta-add.json")
	require.NoError(b, err)

	incrementalOptions := IndexerOptions{
		PackageStorageBucketInternal: "gs://" + internalStorage.FakePackageStorageBucketInternal,
		WatchInterval:                0,
		IncrementalUpdates:           true,
	}

	logger := util.NewTestLoggerLevel(zapcore.FatalLevel)
	indexer := NewIndexer(logger, internalStorage.ClientNoAuth(fs), incrementalOptions)
	defer indexer.Close(b.Context())

	err = indexer.Init(b.Context())
	require.NoError(b, err)
	loaded := len(indexer.packageList)

	// Set up the delta at revision "2" once — "2" > "1" lexicographically so
	// ListCursorsBetween will find it on every iteration.
	fs, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(b, fs, "2", deltaContent)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Reset cursor so updateIndex sees a live "1"→"2" incremental transition.
		indexer.cursor = "1"
		err = indexer.updateIndex(b.Context())
		require.NoError(b, err, "incremental index update should succeed")
	}
	benchtest.ReportPackages(b, loaded)
}

// deltaWithPackagesCopiedToUpdated wraps the index "packages" array as the
// delta "updated" list. Package objects are copied unchanged; no field is
// rewritten. The index must be a {"packages":[...]} document. A pretty-printed
// one, such as defaultBenchmarkSearchIndexPath, is compacted first; a compact
// one, such as the production index, is used as is, without an extra copy.
func deltaWithPackagesCopiedToUpdated(indexContent []byte) ([]byte, error) {
	const prefix = `{"packages":`
	indexContent = bytes.TrimSpace(indexContent)
	if !bytes.HasPrefix(indexContent, []byte(prefix)) {
		var compacted bytes.Buffer
		if err := json.Compact(&compacted, indexContent); err != nil {
			return nil, fmt.Errorf("can't compact search index: %w", err)
		}
		indexContent = compacted.Bytes()
	}
	if !bytes.HasPrefix(indexContent, []byte(prefix)) || !bytes.HasSuffix(indexContent, []byte("}")) {
		return nil, fmt.Errorf("search index must be a {\"packages\":[...]} document")
	}
	packagesArray := indexContent[len(prefix) : len(indexContent)-1]
	if len(packagesArray) == 0 || packagesArray[0] != '[' {
		return nil, fmt.Errorf("search index packages field is not an array")
	}
	delta := make([]byte, 0, len(packagesArray)+len(`{"added":[],"updated":,"removed":[]}`))
	delta = append(delta, `{"added":[],"updated":`...)
	delta = append(delta, packagesArray...)
	delta = append(delta, `,"removed":[]}`...)
	return delta, nil
}

func TestDeltaWithPackagesCopiedToUpdated(t *testing.T) {
	index := []byte(`{"packages":[{"package_manifest":{"name":"a","version":"1.0.0"}}]}`)
	delta, err := deltaWithPackagesCopiedToUpdated(index)
	require.NoError(t, err)
	assert.JSONEq(t, `{"added":[],"updated":[{"package_manifest":{"name":"a","version":"1.0.0"}}],"removed":[]}`, string(delta))

	prettyIndex := []byte("{\n  \"packages\": [\n    {\"package_manifest\": {\"name\": \"a\", \"version\": \"1.0.0\"}}\n  ]\n}\n")
	delta, err = deltaWithPackagesCopiedToUpdated(prettyIndex)
	require.NoError(t, err)
	assert.JSONEq(t, `{"added":[],"updated":[{"package_manifest":{"name":"a","version":"1.0.0"}}],"removed":[]}`, string(delta))

	_, err = deltaWithPackagesCopiedToUpdated([]byte(`{"packages":{}}`))
	assert.Error(t, err)

	_, err = deltaWithPackagesCopiedToUpdated([]byte(`{"cursor":"1","packages":[]}`))
	assert.Error(t, err)

	_, err = deltaWithPackagesCopiedToUpdated([]byte(`{"packages":[`))
	assert.Error(t, err)
}

// BenchmarkIndexerUpdateIndex_FullReload measures a full reload of the search
// index (see defaultBenchmarkSearchIndexPath). Revision "2" is published once; each
// iteration resets the cursor so updateIndex downloads and parses that index
// again. Compare with BenchmarkIndexerUpdateIndex_IncrementalAllUpdated.
// Set EPR_BENCHMARK_HEAP=true to also report heap metrics (see benchtest.HeapMeter).
func BenchmarkIndexerUpdateIndex_FullReload(b *testing.B) {
	indexPath := benchtest.SearchIndexPath(b, defaultBenchmarkSearchIndexPath)

	fs := internalStorage.PrepareFakeServer(b, indexPath)
	defer func() { fs.Stop() }()

	logger := util.NewTestLoggerLevel(zapcore.FatalLevel)
	indexer := NewIndexer(logger, internalStorage.ClientNoAuth(fs), FakeIndexerOptions)
	defer indexer.Close(b.Context())

	err := indexer.Init(b.Context())
	require.NoError(b, err)
	loaded := len(indexer.packageList)

	fs, indexer.storageClient = internalStorage.UpdateFakeServer(b, fs, "2", indexPath)

	heap := benchtest.NewHeapMeter(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		indexer.cursor = "1"
		heap.Measure(func() any {
			err = indexer.updateIndex(b.Context())
			require.NoError(b, err, "index should be updated successfully")
			return indexer
		})
		// Guard against an iteration that returns early with "cursor is up-to-date".
		require.Equal(b, "2", indexer.cursor, "updateIndex should move the cursor to the published revision")
	}
	heap.Report()
	benchtest.ReportIndexBytes(b, indexPath)
	benchtest.ReportPackages(b, loaded)
}

// BenchmarkIndexerUpdateIndex_IncrementalAllUpdated measures an incremental
// update whose "updated" list is every package from the benchmark search index
// (see defaultBenchmarkSearchIndexPath), copied unchanged. Compare with
// BenchmarkIndexerUpdateIndex_FullReload.
// Set EPR_BENCHMARK_HEAP=true to also report heap metrics (see benchtest.HeapMeter).
func BenchmarkIndexerUpdateIndex_IncrementalAllUpdated(b *testing.B) {
	indexPath := benchtest.SearchIndexPath(b, defaultBenchmarkSearchIndexPath)

	indexContent, err := os.ReadFile(indexPath)
	require.NoError(b, err)
	deltaContent, err := deltaWithPackagesCopiedToUpdated(indexContent)
	require.NoError(b, err)
	indexContent = nil

	fs := internalStorage.PrepareFakeServer(b, indexPath)
	defer func() { fs.Stop() }()

	incrementalOptions := IndexerOptions{
		PackageStorageBucketInternal: "gs://" + internalStorage.FakePackageStorageBucketInternal,
		WatchInterval:                0,
		IncrementalUpdates:           true,
	}

	logger := util.NewTestLoggerLevel(zapcore.FatalLevel)
	indexer := NewIndexer(logger, internalStorage.ClientNoAuth(fs), incrementalOptions)
	defer indexer.Close(b.Context())

	err = indexer.Init(b.Context())
	require.NoError(b, err)
	loaded := len(indexer.packageList)

	fs, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(b, fs, "2", deltaContent)

	// Confirm the delta replaces every package in place and does not change the count.
	indexer.cursor = "1"
	err = indexer.updateIndex(b.Context())
	require.NoError(b, err, "incremental index update should succeed")
	require.Equal(b, loaded, len(indexer.packageList))

	heap := benchtest.NewHeapMeter(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		indexer.cursor = "1"
		heap.Measure(func() any {
			err = indexer.updateIndex(b.Context())
			require.NoError(b, err, "incremental index update should succeed")
			return indexer
		})
		// Guard against an iteration that returns early with "cursor is up-to-date".
		require.Equal(b, "2", indexer.cursor, "updateIndex should move the cursor to the published revision")
	}
	heap.Report()
	benchtest.ReportIndexBytes(b, indexPath)
	benchtest.ReportPackages(b, loaded)
}

// BenchmarkIndexerGet measures package listings with common filters on the
// benchmark search index (see defaultBenchmarkSearchIndexPath).
func BenchmarkIndexerGet(b *testing.B) {
	// given
	fs := internalStorage.PrepareFakeServer(b, benchtest.SearchIndexPath(b, defaultBenchmarkSearchIndexPath))
	defer fs.Stop()

	logger := util.NewTestLoggerLevel(zapcore.FatalLevel)
	indexer := NewIndexer(logger, internalStorage.ClientNoAuth(fs), FakeIndexerOptions)
	defer indexer.Close(b.Context())

	err := indexer.Init(b.Context())
	require.NoError(b, err)
	loaded := len(indexer.packageList)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		indexer.Get(b.Context(), &packages.GetOptions{})
		indexer.Get(b.Context(), &packages.GetOptions{
			Filter: &packages.Filter{
				AllVersions: true,
				Prerelease:  true,
			},
		})
		indexer.Get(b.Context(), &packages.GetOptions{Filter: &packages.Filter{
			AllVersions: false,
			Prerelease:  false,
		}})
		indexer.Get(b.Context(), &packages.GetOptions{Filter: &packages.Filter{
			AllVersions: false,
			Prerelease:  false,
			SpecMin:     semver.MustParse("3.0.0"),
			SpecMax:     semver.MustParse("3.3.0"),
		}})
	}
	benchtest.ReportPackages(b, loaded)
}

// indexerGetFiltersCases are the requests measured by
// BenchmarkIndexerGetFilters: the filters Kibana sends (kibana.version,
// agent.version, spec.min and spec.max), alone and combined.
var indexerGetFiltersCases = []struct {
	name   string
	filter packages.Filter
}{
	{"kibana", packages.Filter{KibanaVersion: semver.MustParse("9.2.0")}},
	{"kibana-prerelease", packages.Filter{Prerelease: true, KibanaVersion: semver.MustParse("9.2.0")}},
	{"kibana-all-prerelease", packages.Filter{AllVersions: true, Prerelease: true, KibanaVersion: semver.MustParse("9.2.0")}},
	{"agent", packages.Filter{Prerelease: true, AgentVersion: semver.MustParse("9.2.0")}},
	{"spec", packages.Filter{SpecMin: semver.MustParse("2.3"), SpecMax: semver.MustParse("3.5")}},
	{"kibana-spec", packages.Filter{Prerelease: true, KibanaVersion: semver.MustParse("9.2.0"), SpecMin: semver.MustParse("2.3"), SpecMax: semver.MustParse("3.5")}},
}

// BenchmarkIndexerGetFilters measures one package listing per operation, for
// each of indexerGetFiltersCases, on the benchmark search index (see
// defaultBenchmarkSearchIndexPath). Unlike BenchmarkIndexerGet, each case is
// a single request, so the cost of each filter can be compared. The index is
// loaded once for all the cases.
func BenchmarkIndexerGetFilters(b *testing.B) {
	indexer, loaded := newGetFiltersIndexer(b)

	for _, c := range indexerGetFiltersCases {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				filter := c.filter
				_, err := indexer.Get(b.Context(), &packages.GetOptions{Filter: &filter})
				if err != nil {
					b.Fatal(err)
				}
			}
			benchtest.ReportPackages(b, loaded)
		})
	}
}

// TestIndexerGetFiltersCases runs every case of BenchmarkIndexerGetFilters
// once on the default benchmark index. CI doesn't run benchmarks, and
// TestBenchmarksRun can't check benchmarks with sub-benchmarks (testing.Benchmark
// doesn't return their metrics), so this is what catches a broken case. Every
// case must match packages, otherwise it would measure an empty listing.
func TestIndexerGetFiltersCases(t *testing.T) {
	// What TestBenchmarksRun checks for the other benchmarks: the benchmark
	// loads the index named by EPR_BENCHMARK_INDEX, not its default one.
	t.Run("loads the index named by "+benchtest.SearchIndexEnv, func(t *testing.T) {
		t.Setenv(benchtest.SearchIndexEnv, "testdata/search-index-all-small.json")
		_, loaded := newGetFiltersIndexer(t)
		assert.Equal(t, 2, loaded, "packages in testdata/search-index-all-small.json")
	})

	t.Setenv(benchtest.SearchIndexEnv, "")
	indexer, _ := newGetFiltersIndexer(t)

	for _, c := range indexerGetFiltersCases {
		t.Run(c.name, func(t *testing.T) {
			filter := c.filter
			result, err := indexer.Get(t.Context(), &packages.GetOptions{Filter: &filter})
			require.NoError(t, err)
			assert.NotEmpty(t, result, "the case must match packages")
		})
	}
}

// newGetFiltersIndexer loads the benchmark search index (see
// defaultBenchmarkSearchIndexPath) with the storage indexer, and returns the
// indexer and the number of packages loaded.
func newGetFiltersIndexer(tb testing.TB) (*Indexer, int) {
	tb.Helper()
	fs := internalStorage.PrepareFakeServer(tb, benchtest.SearchIndexPath(tb, defaultBenchmarkSearchIndexPath))
	tb.Cleanup(fs.Stop)

	logger := util.NewTestLoggerLevel(zapcore.FatalLevel)
	indexer := NewIndexer(logger, internalStorage.ClientNoAuth(fs), FakeIndexerOptions)
	tb.Cleanup(func() { _ = indexer.Close(context.Background()) })
	require.NoError(tb, indexer.Init(tb.Context()))

	return indexer, len(indexer.packageList)
}

func TestGet_ListPackages(t *testing.T) {
	t.Parallel()

	// given
	fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-full.json")
	t.Cleanup(fs.Stop)
	indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), FakeIndexerOptions)
	t.Cleanup(func() { indexer.Close(context.Background()) })

	err := indexer.Init(t.Context())
	require.NoError(t, err, "storage indexer must be initialized properly")

	cases := []struct {
		name            string
		options         *packages.GetOptions
		expected        int
		expectedName    string
		expectedVersion string
	}{
		{
			name:     "all packages filter nil",
			options:  &packages.GetOptions{},
			expected: 1139,
		},
		{
			name: "all versions of packages including prerelease",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					AllVersions: true,
					Prerelease:  true,
				},
			},
			expected: 1139,
		},
		{
			name: "latest versions of packages not including prerelease",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					AllVersions: false,
					Prerelease:  false,
				},
			},
			expected: 121,
		},
		{
			name: "all packages with all versions and no prerelease",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					AllVersions: true,
				},
			},
			expected: 664,
		},
		{
			name: "all packages with latest versions and no prerelease",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					Prerelease: false,
				},
			},
			expected: 121,
		},
		{
			name: "all packages prerelease",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					Prerelease: true,
				},
			},
			expected: 151,
		},
		{
			name: "all zeek packages with prerelease",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					AllVersions: true,
					Prerelease:  true,
					PackageName: "zeek",
				},
			},
			expected: 17,
		},
		{
			name: "all packages of a given category",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					AllVersions: true,
					Prerelease:  true,
					Category:    "datastore",
				},
			},
			expected: 75,
		},
		{
			name: "all packages with all versions of a giventype",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					AllVersions: true,
					Prerelease:  true,
					PackageType: "solution",
				},
			},
			expected: 2,
		},
		{
			name: "one package of a giventype",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					Prerelease:     true,
					PackageName:    "tomcat",
					PackageVersion: "0.3.0",
				},
			},
			expected: 1,
		},
		{
			name: "unknown package",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					PackageName: "qwertyuiop",
					PackageType: "integration",
				},
			},
			expected: 0,
		},
		{
			name: "packages in a specific spec version range",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					AllVersions: false,
					Prerelease:  false,
					SpecMin:     semver.MustParse("1.1"),
					SpecMax:     semver.MustParse("1.1"),
				},
			},
			expected: 1,
		},
		{
			name: "filtering packages with uptime capabilities",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					AllVersions:  false,
					Prerelease:   false,
					Capabilities: []string{"uptime"},
				},
			},
			expected: 121,
		},
		{
			name: "filtering packages with security capabilities",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					AllVersions:  false,
					Prerelease:   false,
					Capabilities: []string{"security"},
				},
			},
			expected: 121,
		},
		{
			name: "latest package",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					PackageName: "apm",
					PackageType: "integration",
				},
			},
			expected:        1,
			expectedName:    "apm",
			expectedVersion: "8.2.0",
		},
		{
			name: "all apache packages with deprecated notice included",
			options: &packages.GetOptions{
				Filter: &packages.Filter{
					AllVersions: true,
					PackageName: "apache",
				},
			},
			expected: 4,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			// when
			foundPackages, err := indexer.Get(t.Context(), c.options)
			// then
			require.NoError(t, err, "packages should be returned")
			require.Len(t, foundPackages, c.expected)
			if c.expectedName != "" {
				assert.Equal(t, c.expectedName, foundPackages[0].Name)
			}
			if c.expectedVersion != "" {
				assert.Equal(t, c.expectedVersion, foundPackages[0].Version)
			}
		})
	}
}

func TestGet_IndexUpdated(t *testing.T) {
	t.Parallel()

	// given
	fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
	t.Cleanup(func() { fs.Stop() })

	indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), FakeIndexerOptions)
	t.Cleanup(func() { indexer.Close(context.Background()) })

	err := indexer.Init(t.Context())
	require.NoError(t, err, "storage indexer must be initialized properly")

	// when
	foundPackages, err := indexer.Get(t.Context(), &packages.GetOptions{
		Filter: &packages.Filter{
			PackageName: "1password",
			PackageType: "integration",
			Prerelease:  true,
		},
	})

	// then
	require.NoError(t, err, "packages should be returned")
	require.Len(t, foundPackages, 1)
	require.Equal(t, "1password", foundPackages[0].Name)
	require.Equal(t, "0.2.0", foundPackages[0].Version)

	// when: index update is performed adding new packages
	const secondRevision = "2"
	fs, indexer.storageClient = internalStorage.UpdateFakeServer(t, fs, secondRevision, "testdata/search-index-all-full.json")
	err = indexer.updateIndex(t.Context())
	require.NoError(t, err, "index should be updated successfully")

	foundPackages, err = indexer.Get(t.Context(), &packages.GetOptions{
		Filter: &packages.Filter{
			PackageName: "1password",
			PackageType: "integration",
			Prerelease:  true,
		},
	})

	// then
	require.NoError(t, err, "packages should be returned")
	require.Len(t, foundPackages, 1)
	require.Equal(t, "1password", foundPackages[0].Name)
	require.Equal(t, "1.4.0", foundPackages[0].Version)

	// when: index update is performed removing packages
	const thirdRevision = "3"
	fs, indexer.storageClient = internalStorage.UpdateFakeServer(t, fs, thirdRevision, "testdata/search-index-all-small.json")
	err = indexer.updateIndex(t.Context())
	require.NoError(t, err, "index should be updated successfully")

	foundPackages, err = indexer.Get(t.Context(), &packages.GetOptions{
		Filter: &packages.Filter{
			PackageName: "1password",
			PackageType: "integration",
			Prerelease:  true,
		},
	})

	// then
	require.NoError(t, err, "packages should be returned")
	require.Len(t, foundPackages, 1)
	require.Equal(t, "1password", foundPackages[0].Name)
	require.Equal(t, "0.2.0", foundPackages[0].Version)

	// when: index update is performed updating some field of an existing pacakage
	fs, indexer.storageClient = internalStorage.UpdateFakeServer(t, fs, "4", "testdata/search-index-all-small-updated-fields.json")
	err = indexer.updateIndex(t.Context())
	require.NoError(t, err, "index should be updated successfully")

	foundPackages, err = indexer.Get(t.Context(), &packages.GetOptions{
		Filter: &packages.Filter{
			PackageName: "1password",
			PackageType: "integration",
			Prerelease:  true,
		},
	})

	// then
	// Adding new fields require to update packages.Package struct definition
	// Tested updating one of the known fields (title)
	require.NoError(t, err, "packages should be returned")
	require.Len(t, foundPackages, 1)
	require.Equal(t, "1password", foundPackages[0].Name)
	require.Equal(t, "0.2.0", foundPackages[0].Version)
	require.Equal(t, "1Password Events Reporting UPDATED", *foundPackages[0].Title)
}

func TestIncrementalUpdate(t *testing.T) {
	t.Parallel()

	incrementalOptions := IndexerOptions{
		PackageStorageBucketInternal: "gs://" + internalStorage.FakePackageStorageBucketInternal,
		WatchInterval:                0,
		IncrementalUpdates:           true,
	}

	readDeltaFile := func(t *testing.T, path string) []byte {
		t.Helper()
		content, err := os.ReadFile(path)
		require.NoError(t, err, "delta test data file must be readable")
		return content
	}

	t.Run("add_package", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		err := indexer.Init(t.Context())
		require.NoError(t, err)

		deltaContent := readDeltaFile(t, "testdata/search-index-delta-add.json")
		_, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "2", deltaContent)

		err = indexer.updateIndex(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "2", indexer.cursor, "cursor must advance to the applied revision")

		foundPackages, err := indexer.Get(t.Context(), &packages.GetOptions{
			Filter: &packages.Filter{AllVersions: true, Prerelease: true, PackageName: "1password"},
		})
		require.NoError(t, err)
		require.Len(t, foundPackages, 3, "should have original 2 packages plus the new 0.3.0")

		versions := make(map[string]bool)
		for _, p := range foundPackages {
			versions[p.Version] = true
		}
		assert.True(t, versions["0.3.0"], "new 0.3.0 package must be present")
		assert.True(t, versions["0.1.1"], "original 0.1.1 package must be present")
		assert.True(t, versions["0.2.0"], "original 0.2.0 package must be present")
	})

	t.Run("remove_package", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		err := indexer.Init(t.Context())
		require.NoError(t, err)

		deltaContent := readDeltaFile(t, "testdata/search-index-delta-remove.json")
		_, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "2", deltaContent)

		err = indexer.updateIndex(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "2", indexer.cursor, "cursor must advance to the applied revision")

		foundPackages, err := indexer.Get(t.Context(), &packages.GetOptions{
			Filter: &packages.Filter{AllVersions: true, Prerelease: true, PackageName: "1password"},
		})
		require.NoError(t, err)
		require.Len(t, foundPackages, 1, "0.1.1 should have been removed")
		assert.Equal(t, "0.2.0", foundPackages[0].Version)
	})

	t.Run("update_package_fields", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		err := indexer.Init(t.Context())
		require.NoError(t, err)

		deltaContent := readDeltaFile(t, "testdata/search-index-delta-update.json")
		_, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "2", deltaContent)

		err = indexer.updateIndex(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "2", indexer.cursor, "cursor must advance to the applied revision")

		foundPackages, err := indexer.Get(t.Context(), &packages.GetOptions{
			Filter: &packages.Filter{PackageName: "1password", PackageVersion: "0.2.0", Prerelease: true},
		})
		require.NoError(t, err)
		require.Len(t, foundPackages, 1)
		require.NotNil(t, foundPackages[0].Title)
		assert.Equal(t, "1Password Events Reporting UPDATED DELTA", *foundPackages[0].Title)
	})

	t.Run("update_is_full_replacement", func(t *testing.T) {
		// Verifies that an updated package is fully replaced, not merged with the original.
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		err := indexer.Init(t.Context())
		require.NoError(t, err)

		deltaContent := readDeltaFile(t, "testdata/search-index-delta-update.json")
		_, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "2", deltaContent)

		err = indexer.updateIndex(t.Context())
		require.NoError(t, err)

		allPackages, err := indexer.Get(t.Context(), &packages.GetOptions{
			Filter: &packages.Filter{AllVersions: true, Prerelease: true, PackageName: "1password"},
		})
		require.NoError(t, err)
		// Exact count: update must not duplicate — still exactly 2 versions.
		require.Len(t, allPackages, 2, "update must replace, not duplicate the package entry")

		byVersion := make(map[string]*packages.Package)
		for _, p := range allPackages {
			pkg := p
			byVersion[p.Version] = pkg
		}

		require.Contains(t, byVersion, "0.2.0")
		require.Contains(t, byVersion, "0.1.1")

		updated := byVersion["0.2.0"]
		require.NotNil(t, updated.Title)
		assert.Equal(t, "1Password Events Reporting UPDATED DELTA", *updated.Title, "0.2.0 title must reflect the delta, not the original")

		untouched := byVersion["0.1.1"]
		require.NotNil(t, untouched.Title)
		assert.Equal(t, "1Password Events Reporting", *untouched.Title, "0.1.1 must not be affected by the update delta")
	})

	t.Run("update_removes_absent_fields", func(t *testing.T) {
		// Verifies that a delta update is a full replacement: fields present in the
		// original but absent from the delta entry must not survive in the result.
		// Seed: 1password 0.2.0 has categories=["security"] and no group.
		// Delta: replaces with a manifest that has group="observability", schema="otel",
		// metadata.group and no categories.
		// Expected: group, schema and metadata are set, categories is empty.
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		err := indexer.Init(t.Context())
		require.NoError(t, err)

		deltaContent := readDeltaFile(t, "testdata/search-index-delta-update-field-removal.json")
		_, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "2", deltaContent)

		err = indexer.updateIndex(t.Context())
		require.NoError(t, err)

		allPackages, err := indexer.Get(t.Context(), &packages.GetOptions{
			Filter: &packages.Filter{AllVersions: true, Prerelease: true, PackageName: "1password"},
		})
		require.NoError(t, err)
		require.Len(t, allPackages, 2)

		byVersion := make(map[string]*packages.Package)
		for _, p := range allPackages {
			pkg := p
			byVersion[p.Version] = pkg
		}

		updated := byVersion["0.2.0"]
		require.NotNil(t, updated)
		assert.Equal(t, "observability", updated.Group, "group from delta must be present")
		assert.Equal(t, "otel", updated.Schema, "schema from delta must be present")
		require.NotNil(t, updated.Metadata, "metadata from delta must be present")
		require.NotNil(t, updated.Metadata.Group)
		assert.Equal(t, "Observability", updated.Metadata.Group.Title)
		assert.Equal(t, []packages.Image{{
			Src:  "/img/logo_group.svg",
			Path: "/package/1password/0.2.0/img/logo_group.svg",
		}}, updated.Metadata.Group.Icons)
		assert.Empty(t, updated.Categories, "categories absent from delta must not survive in the result")
	})

	t.Run("multiple_deltas_in_order", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		err := indexer.Init(t.Context())
		require.NoError(t, err)

		// revision "2": add 0.3.0
		fs, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "2", readDeltaFile(t, "testdata/search-index-delta-add.json"))
		// revision "3": remove 0.1.1
		fs, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "3", readDeltaFile(t, "testdata/search-index-delta-remove.json"))
		// revision "4": update 0.2.0 title — cursor.json now points to "4"
		_, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "4", readDeltaFile(t, "testdata/search-index-delta-update.json"))

		// single updateIndex call should apply all three deltas
		err = indexer.updateIndex(t.Context())
		require.NoError(t, err)
		assert.Equal(t, "4", indexer.cursor, "cursor must advance to the last applied revision")

		foundPackages, err := indexer.Get(t.Context(), &packages.GetOptions{
			Filter: &packages.Filter{AllVersions: true, Prerelease: true, PackageName: "1password"},
		})
		require.NoError(t, err)
		require.Len(t, foundPackages, 2, "0.1.1 removed, 0.2.0 and 0.3.0 remain")

		versions := make(map[string]*packages.Package)
		for _, p := range foundPackages {
			pkg := p
			versions[p.Version] = pkg
		}
		assert.Contains(t, versions, "0.2.0")
		assert.Contains(t, versions, "0.3.0")
		assert.NotContains(t, versions, "0.1.1")
		if p, ok := versions["0.2.0"]; ok {
			require.NotNil(t, p.Title)
			assert.Equal(t, "1Password Events Reporting UPDATED DELTA", *p.Title)
		}
	})

	t.Run("flag_off_uses_full_sync", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), FakeIndexerOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		err := indexer.Init(t.Context())
		require.NoError(t, err)

		_, indexer.storageClient = internalStorage.UpdateFakeServer(t, fs, "2", "testdata/search-index-all-full.json")
		err = indexer.updateIndex(t.Context())
		require.NoError(t, err)

		foundPackages, err := indexer.Get(t.Context(), &packages.GetOptions{
			Filter: &packages.Filter{AllVersions: true, Prerelease: true},
		})
		require.NoError(t, err)
		assert.Len(t, foundPackages, 1139, "full sync should have loaded all packages")
	})

	t.Run("same_cursor_skips", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		err := indexer.Init(t.Context())
		require.NoError(t, err)

		// cursor still "1" — no change on server
		err = indexer.updateIndex(t.Context())
		require.NoError(t, err)

		foundPackages, err := indexer.Get(t.Context(), &packages.GetOptions{
			Filter: &packages.Filter{AllVersions: true, Prerelease: true, PackageName: "1password"},
		})
		require.NoError(t, err)
		assert.Len(t, foundPackages, 2, "package list should be unchanged")
	})

	t.Run("startup_always_full_sync", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		// cursor is "" on startup — must do full sync even with IncrementalUpdates: true
		err := indexer.Init(t.Context())
		require.NoError(t, err)

		foundPackages, err := indexer.Get(t.Context(), &packages.GetOptions{
			Filter: &packages.Filter{AllVersions: true, Prerelease: true, PackageName: "1password"},
		})
		require.NoError(t, err)
		assert.Len(t, foundPackages, 2, "full sync on startup must load all packages")
	})

	t.Run("delta_corrupt_falls_back_to_full_sync", func(t *testing.T) {
		// A delta file that exists but contains invalid JSON (e.g. a write that was
		// truncated mid-flight) must trigger the same full-sync fallback as a missing
		// delta, leaving the indexer in a consistent state.
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		err := indexer.Init(t.Context())
		require.NoError(t, err)

		// Publish a valid search-index-all.json at revision "2" first, then overlay a
		// corrupt delta for the same revision. The full index must survive as the fallback.
		fs, indexer.storageClient = internalStorage.UpdateFakeServer(t, fs, "2", "testdata/search-index-all-full.json")
		_, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "2", []byte(`{invalid json`))

		err = indexer.updateIndex(t.Context())
		require.NoError(t, err, "corrupt delta must fall back to full sync without error")
		assert.Equal(t, "2", indexer.cursor, "cursor must advance even when delta was corrupt")

		foundPackages, err := indexer.Get(t.Context(), &packages.GetOptions{
			Filter: &packages.Filter{AllVersions: true, Prerelease: true},
		})
		require.NoError(t, err)
		assert.Len(t, foundPackages, 1139, "fallback full sync must load all packages")
	})

	t.Run("delta_corrupt_no_full_index_returns_error", func(t *testing.T) {
		// When a delta is corrupt AND no search-index-all.json exists for that revision,
		// updateIndex must return an error and leave the cursor unchanged.
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		err := indexer.Init(t.Context())
		require.NoError(t, err)

		// Publish only a corrupt delta for revision "2" — no search-index-all.json.
		_, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "2", []byte(`{invalid json`))

		err = indexer.updateIndex(t.Context())
		require.Error(t, err, "must return an error when both delta and full index are unavailable")
		assert.Equal(t, "1", indexer.cursor, "cursor must not advance when update fails")
	})

	t.Run("delta_missing_falls_back_to_full_sync", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		err := indexer.Init(t.Context())
		require.NoError(t, err)

		// revision "2" has a full search-index-all.json but no delta file
		_, indexer.storageClient = internalStorage.UpdateFakeServer(t, fs, "2", "testdata/search-index-all-full.json")

		err = indexer.updateIndex(t.Context())
		require.NoError(t, err)

		foundPackages, err := indexer.Get(t.Context(), &packages.GetOptions{
			Filter: &packages.Filter{AllVersions: true, Prerelease: true},
		})
		require.NoError(t, err)
		assert.Len(t, foundPackages, 1139, "fallback full sync should have loaded all packages")
	})

	// This test is intentionally racy without the fix in applyDelta that allocates a
	// fresh backing array. Run with -race to detect regressions.
	t.Run("concurrent_get_and_apply_delta", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		err := indexer.Init(t.Context())
		require.NoError(t, err)

		deltaContent := readDeltaFile(t, "testdata/search-index-delta-add.json")
		_, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "2", deltaContent)

		var wg sync.WaitGroup
		for range 50 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = indexer.Get(t.Context(), &packages.GetOptions{})
			}()
		}

		err = indexer.updateIndex(t.Context())
		require.NoError(t, err)
		wg.Wait()
	})

	// Exercises the deprecated-propagation write path during concurrent Get calls.
	// The seed contains a deprecated package so deprecatedPackages is populated after
	// full sync. The delta adds a new version of the same package — applyDelta reuses
	// the existing *Package pointer for the unchanged entry, then
	// PropagateLatestDeprecatedInfoToPackageList writes through it. Run with -race to
	// detect a regression back to in-place mutation of shared pointers.
	t.Run("concurrent_get_and_apply_delta_with_deprecated", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small-deprecated.json")
		t.Cleanup(fs.Stop)

		indexer := NewIndexer(util.NewTestLogger(), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		err := indexer.Init(t.Context())
		require.NoError(t, err)

		// Add 1password 0.3.0; the seeded 0.2.0 pointer is reused by applyDelta and
		// then written to by PropagateLatestDeprecatedInfoToPackageList.
		deltaContent := readDeltaFile(t, "testdata/search-index-delta-add.json")
		_, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "2", deltaContent)

		var wg sync.WaitGroup
		for range 50 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = indexer.Get(t.Context(), &packages.GetOptions{})
			}()
		}

		err = indexer.updateIndex(t.Context())
		require.NoError(t, err)
		wg.Wait()
	})
}

func TestIncrementalUpdateLogs(t *testing.T) {
	t.Parallel()

	incrementalOptions := IndexerOptions{
		PackageStorageBucketInternal: "gs://" + internalStorage.FakePackageStorageBucketInternal,
		WatchInterval:                0,
		IncrementalUpdates:           true,
	}

	readDeltaFile := func(t *testing.T, path string) []byte {
		t.Helper()
		content, err := os.ReadFile(path)
		require.NoError(t, err, "delta test data file must be readable")
		return content
	}

	newObservedIndexer := func(t *testing.T, fs *fakestorage.Server) (*Indexer, *observer.ObservedLogs) {
		t.Helper()
		core, logs := observer.New(zapcore.DebugLevel)
		indexer := NewIndexer(zap.New(core), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })
		return indexer, logs
	}

	// findOne returns the context of the single entry logged with msg.
	findOne := func(t *testing.T, logs *observer.ObservedLogs, msg string) map[string]any {
		t.Helper()
		entries := logs.FilterMessage(msg).All()
		require.Len(t, entries, 1, "expected exactly one %q entry", msg)
		return entries[0].ContextMap()
	}

	assertNoBareObjectFields := func(t *testing.T, logs *observer.ObservedLogs) {
		t.Helper()
		for _, entry := range logs.All() {
			for _, key := range []string{"cursor", "package"} {
				assert.NotContains(t, entry.ContextMap(), key, "entry %q must not use a bare %s field", entry.Message, key)
			}
		}
	}

	t.Run("full_sync_on_startup", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)
		indexer, logs := newObservedIndexer(t, fs)

		require.NoError(t, indexer.Init(t.Context()))

		willUpdate := findOne(t, logs, "cursor will be updated")
		assert.Equal(t, "", willUpdate["cursor.current"])
		assert.Equal(t, "1", willUpdate["cursor.next"])

		downloaded := findOne(t, logs, "Downloaded new search-index-all index")
		assert.Equal(t, "1", downloaded["cursor.current"])

		assertNoBareObjectFields(t, logs)
	})

	t.Run("cursor_unchanged", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)
		core, logs := observer.New(zapcore.DebugLevel)
		indexer := NewIndexer(zap.New(core), internalStorage.ClientNoAuth(fs), incrementalOptions)
		t.Cleanup(func() { indexer.Close(context.Background()) })

		require.NoError(t, indexer.Init(t.Context()))
		logs.TakeAll()

		require.NoError(t, indexer.updateIndex(t.Context()))

		entries := logs.FilterMessage("cursor is up-to-date").All()
		require.Len(t, entries, 1)
		assert.Equal(t, zapcore.DebugLevel, entries[0].Level, "an unchanged cursor must not log at info on every poll")
		assert.Equal(t, "1", entries[0].ContextMap()["cursor.current"])
		assert.Empty(t, logs.FilterMessage("cursor will be updated").All())
	})

	t.Run("no_revisions_between_cursors", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)
		indexer, logs := newObservedIndexer(t, fs)

		require.NoError(t, indexer.Init(t.Context()))
		logs.TakeAll()

		// The bucket's latest cursor is "1"; a local cursor ahead of it leaves no
		// revision folder in (current, latest], as after a cursor rollback.
		indexer.cursor = "2"
		require.NoError(t, indexer.updateIndex(t.Context()))

		noRevisions := findOne(t, logs, "no revisions found between cursors, index not updated")
		assert.Equal(t, "2", noRevisions["cursor.current"])
		assert.Equal(t, "1", noRevisions["cursor.next"])
		assert.Contains(t, noRevisions, "event.duration")
		assert.Empty(t, logs.FilterMessage("index updated incrementally").All())
		assert.Equal(t, "2", indexer.cursor, "cursor must not move when no revision was applied")
	})

	t.Run("multiple_deltas", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)
		indexer, logs := newObservedIndexer(t, fs)

		require.NoError(t, indexer.Init(t.Context()))
		logs.TakeAll()

		fs, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "2", readDeltaFile(t, "testdata/search-index-delta-add.json"))
		fs, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "3", readDeltaFile(t, "testdata/search-index-delta-remove.json"))
		_, indexer.storageClient = internalStorage.UpdateFakeServerWithDelta(t, fs, "4", readDeltaFile(t, "testdata/search-index-delta-update.json"))

		require.NoError(t, indexer.updateIndex(t.Context()))

		willUpdate := findOne(t, logs, "cursor will be updated")
		assert.Equal(t, "1", willUpdate["cursor.current"])
		assert.Equal(t, "4", willUpdate["cursor.next"])

		applied := logs.FilterMessage("applied delta").All()
		require.Len(t, applied, 3)
		expected := []struct {
			cursor                  string
			added, updated, removed int64
		}{
			{cursor: "2", added: 1},
			{cursor: "3", removed: 1},
			{cursor: "4", updated: 1},
		}
		for j, want := range expected {
			fields := applied[j].ContextMap()
			assert.Equal(t, want.cursor, fields["cursor.current"])
			assert.Equal(t, want.added, fields["delta.added"], "delta.added for cursor %s", want.cursor)
			assert.Equal(t, want.updated, fields["delta.updated"], "delta.updated for cursor %s", want.cursor)
			assert.Equal(t, want.removed, fields["delta.removed"], "delta.removed for cursor %s", want.cursor)
		}

		for _, msg := range []string{"added package", "removed package", "updated package"} {
			fields := findOne(t, logs, msg)
			assert.NotEmpty(t, fields["package.name"], "package.name in %q", msg)
			assert.NotEmpty(t, fields["package.version"], "package.version in %q", msg)
		}

		summary := findOne(t, logs, "index updated incrementally")
		assert.Equal(t, "4", summary["cursor.current"])
		assert.Equal(t, int64(3), summary["delta.pending"])
		assert.Equal(t, int64(3), summary["delta.applied"])
		assert.Equal(t, int64(0), summary["delta.fallbacks"])
		assert.Contains(t, summary, "event.duration")

		assertNoBareObjectFields(t, logs)
	})

	t.Run("delta_missing_falls_back", func(t *testing.T) {
		t.Parallel()

		fs := internalStorage.PrepareFakeServer(t, "testdata/search-index-all-small.json")
		t.Cleanup(fs.Stop)
		indexer, logs := newObservedIndexer(t, fs)

		require.NoError(t, indexer.Init(t.Context()))
		logs.TakeAll()

		_, indexer.storageClient = internalStorage.UpdateFakeServer(t, fs, "2", "testdata/search-index-all-full.json")

		require.NoError(t, indexer.updateIndex(t.Context()))

		warn := findOne(t, logs, "failed to load delta, falling back to full sync for timestamp")
		assert.Equal(t, "2", warn["cursor.current"])

		fallback := findOne(t, logs, "downloaded search-index-all for cursor (delta fallback)")
		assert.Equal(t, "2", fallback["cursor.current"])
		assert.Equal(t, "1139", fallback["index.packages.size"])

		replaced := findOne(t, logs, "index fully replaced from search-index-all (delta fallback)")
		assert.Equal(t, "2", replaced["cursor.current"])
		assert.Equal(t, "1139", replaced["index.packages.size"])

		summary := findOne(t, logs, "index updated incrementally")
		assert.Equal(t, "2", summary["cursor.current"])
		assert.Equal(t, int64(0), summary["delta.applied"])
		assert.Equal(t, int64(1), summary["delta.fallbacks"])

		assertNoBareObjectFields(t, logs)
	})
}

func TestApplyDelta_AddDuplicateSkipped(t *testing.T) {
	// If pd.added contains a package whose name+version is already in i.packageList,
	// applyDelta must not produce a duplicate entry.
	t.Parallel()

	title := "Original"
	existing := &packages.Package{BasePackage: packages.BasePackage{Name: "foo", Version: "1.0.0", Title: &title}}
	other := &packages.Package{BasePackage: packages.BasePackage{Name: "bar", Version: "2.0.0"}}

	indexer := &Indexer{
		logger:      util.NewTestLogger(),
		packageList: packages.Packages{existing, other},
	}

	dupTitle := "Duplicate"
	dup := &packages.Package{BasePackage: packages.BasePackage{Name: "foo", Version: "1.0.0", Title: &dupTitle}}

	indexer.applyDelta(preparedDelta{
		removeKeys: map[string]struct{}{},
		updateMap:  map[string]*packages.Package{},
		added:      packages.Packages{dup},
	})

	require.Len(t, indexer.packageList, 2, "duplicate in added must not create a second entry")

	byKey := make(map[string]*packages.Package)
	for _, p := range indexer.packageList {
		byKey[p.Name+"-"+p.Version] = p
	}
	require.Contains(t, byKey, "foo-1.0.0")
	require.Contains(t, byKey, "bar-2.0.0")
	// The original pointer wins; the duplicate is dropped.
	assert.Equal(t, "Original", *byKey["foo-1.0.0"].Title, "original package must be kept, not the duplicate")
}
