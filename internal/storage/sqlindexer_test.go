// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/elastic/package-registry/internal/benchtest"
	"github.com/elastic/package-registry/internal/database"
	"github.com/elastic/package-registry/internal/util"
	"github.com/elastic/package-registry/packages"
)

// defaultBenchmarkSearchIndexPath is the search index the benchmarks use
// unless EPR_BENCHMARK_INDEX names another one (see benchtest.SearchIndexPath).
const defaultBenchmarkSearchIndexPath = "../../storage/testdata/search-index-all-full.json"

func TestSQLInit(t *testing.T) {
	t.Parallel()

	// given
	db, err := database.NewMemorySQLDB(database.MemorySQLDBOptions{Path: "main"})
	require.NoError(t, err)

	swapDb, err := database.NewMemorySQLDB(database.MemorySQLDBOptions{Path: "swap"})
	require.NoError(t, err)

	options, err := CreateFakeIndexerOptions(db, swapDb)
	require.NoError(t, err)

	fs := PrepareFakeServer(t, "../../storage/testdata/search-index-all-full.json")
	defer fs.Stop()

	indexer := NewIndexer(util.NewTestLogger(), ClientNoAuth(fs), options)
	defer indexer.Close(t.Context())

	// when
	err = indexer.Init(t.Context())

	// then
	require.NoError(t, err)
}

// BenchmarkSQLInit measures the initial load of the benchmark search index
// (see defaultBenchmarkSearchIndexPath) into an empty database.
// Set EPR_BENCHMARK_HEAP=true to also report heap metrics (see benchtest.HeapMeter).
func BenchmarkSQLInit(b *testing.B) {
	// given
	rootFolder := b.TempDir()

	indexPath := benchtest.SearchIndexPath(b, defaultBenchmarkSearchIndexPath)
	fs := PrepareFakeServer(b, indexPath)
	defer fs.Stop()

	logger := util.NewTestLoggerLevel(zapcore.FatalLevel)
	heap := benchtest.NewHeapMeter(b)
	var loaded int
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Databases must be created inside the loop: indexer.Close() closes both of
		// them, so they cannot be shared across iterations. Every iteration also needs
		// to start from an empty database for Init to be measured consistently.
		b.StopTimer()
		folder := filepath.Join(rootFolder, fmt.Sprintf("run-%d", i))
		require.NoError(b, os.MkdirAll(folder, 0o755))

		db, err := database.NewFileSQLDB(database.FileSQLDBOptions{Path: filepath.Join(folder, "test.db")})
		require.NoError(b, err)

		swapDb, err := database.NewFileSQLDB(database.FileSQLDBOptions{Path: filepath.Join(folder, "swap_test.db")})
		require.NoError(b, err)

		options, err := CreateFakeIndexerOptions(db, swapDb)
		require.NoError(b, err)

		indexer := NewIndexer(logger, ClientNoAuth(fs), options)
		b.StartTimer()

		heap.Measure(func() any {
			require.NoError(b, indexer.Init(b.Context()))
			return indexer
		})

		b.StopTimer()
		// Every iteration loads the same index, so counting once is enough, and
		// counting runs a query that reads every package from the database.
		if i == 0 {
			loaded = sqlIndexerPackageCount(b, indexer)
		}
		require.NoError(b, indexer.Close(b.Context()))
		// Keep disk usage bounded, these databases are not small.
		require.NoError(b, os.RemoveAll(folder))
		b.StartTimer()
	}
	heap.Report()
	benchtest.ReportIndexBytes(b, indexPath)
	benchtest.ReportPackages(b, loaded)
}

// BenchmarkSQLIndexerUpdateIndex measures a full update of the database from
// the benchmark search index (see defaultBenchmarkSearchIndexPath), published
// once as revision 2. Every iteration resets the cursor to revision 1, so the
// indexer loads revision 2 again.
// Set EPR_BENCHMARK_HEAP=true to also report heap metrics (see benchtest.HeapMeter).
func BenchmarkSQLIndexerUpdateIndex(b *testing.B) {
	// given
	indexPath := benchtest.SearchIndexPath(b, defaultBenchmarkSearchIndexPath)
	folder := b.TempDir()
	dbPath := filepath.Join(folder, "test.db")
	db, err := database.NewFileSQLDB(database.FileSQLDBOptions{Path: dbPath})
	require.NoError(b, err)

	swapDbPath := filepath.Join(folder, "swap_test.db")
	swapDb, err := database.NewFileSQLDB(database.FileSQLDBOptions{Path: swapDbPath})
	require.NoError(b, err)

	options, err := CreateFakeIndexerOptions(db, swapDb)
	require.NoError(b, err)

	fs := PrepareFakeServer(b, indexPath)
	defer func() { fs.Stop() }()

	logger := util.NewTestLoggerLevel(zapcore.FatalLevel)

	indexer := NewIndexer(logger, ClientNoAuth(fs), options)
	defer indexer.Close(b.Context())

	start := time.Now()
	err = indexer.Init(b.Context())
	b.Logf("Elapsed time init database: %s", time.Since(start))
	require.NoError(b, err)

	// Publish the new revision once: UpdateFakeServer keeps every previous
	// revision, so publishing one per iteration would add a copy of the index
	// to the fake server every time.
	fs, indexer.storageClient = UpdateFakeServer(b, fs, "2", indexPath)

	heap := benchtest.NewHeapMeter(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		indexer.cursor = "1"
		start = time.Now()
		heap.Measure(func() any {
			err = indexer.updateIndex(b.Context())
			require.NoError(b, err, "index should be updated successfully")
			return indexer
		})
		b.Logf("Elapsed time updating database: %s", time.Since(start))
		// Guard against an iteration that returns early with "cursor is up-to-date".
		require.Equal(b, "2", indexer.cursor, "updateIndex should move the cursor to the published revision")
	}
	b.StopTimer()
	loaded := sqlIndexerPackageCount(b, indexer)
	heap.Report()
	benchtest.ReportIndexBytes(b, indexPath)
	benchtest.ReportPackages(b, loaded)
}

func BenchmarkSQLIndexerGet(b *testing.B) {
	// given
	folder := b.TempDir()
	dbPath := filepath.Join(folder, "test.db")
	db, err := database.NewFileSQLDB(database.FileSQLDBOptions{Path: dbPath})
	require.NoError(b, err)

	swapDbPath := filepath.Join(folder, "swap_test.db")
	swapDb, err := database.NewFileSQLDB(database.FileSQLDBOptions{Path: swapDbPath})
	require.NoError(b, err)

	options, err := CreateFakeIndexerOptions(db, swapDb)
	require.NoError(b, err)

	fs := PrepareFakeServer(b, benchtest.SearchIndexPath(b, defaultBenchmarkSearchIndexPath))
	defer fs.Stop()

	logger := util.NewTestLoggerLevel(zapcore.FatalLevel)

	indexer := NewIndexer(logger, ClientNoAuth(fs), options)
	defer indexer.Close(b.Context())

	err = indexer.Init(b.Context())
	require.NoError(b, err)
	loaded := sqlIndexerPackageCount(b, indexer)

	var discoveryPackageFilter packages.Filter
	discoveryFilterDataset, err := packages.NewDiscoveryFilter("fields:process.pid")
	require.NoError(b, err)
	discoveryPackageFilter.Discovery = append(discoveryPackageFilter.Discovery, discoveryFilterDataset)
	discoveryPackageFilter.AllVersions = false
	discoveryPackageFilter.Prerelease = false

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
			SpecMin:     semver.MustParse("3.0"),
			SpecMax:     semver.MustParse("3.3"),
		}})
		indexer.Get(b.Context(), &packages.GetOptions{Filter: &packages.Filter{
			AllVersions:   false,
			Prerelease:    false,
			KibanaVersion: semver.MustParse("9.0.0"),
		}})
		indexer.Get(b.Context(), &packages.GetOptions{Filter: &packages.Filter{
			AllVersions:  false,
			Prerelease:   false,
			Capabilities: []string{"security", "observability"},
		}})
		indexer.Get(b.Context(), &packages.GetOptions{Filter: &packages.Filter{
			AllVersions:  false,
			Prerelease:   false,
			Capabilities: []string{"apm"},
		}})
		indexer.Get(b.Context(), &packages.GetOptions{Filter: &discoveryPackageFilter})
	}
	benchtest.ReportPackages(b, loaded)
}

type sqlLookupTarget struct {
	name, version string
}

// sqlLookupTargets returns the packages BenchmarkSQLIndexerGetStaticsAndArtifacts
// looks up: aws-1.16.4 and zoom-1.2.1, as in the default fixture and the
// production index, or the first and the last package of the index when it
// lacks any of them. all must not be empty.
func sqlLookupTargets(all packages.Packages) []sqlLookupTarget {
	targets := []sqlLookupTarget{{"aws", "1.16.4"}, {"zoom", "1.2.1"}}
	for _, target := range targets {
		if !slices.ContainsFunc(all, func(p *packages.Package) bool {
			return p.Name == target.name && p.Version == target.version
		}) {
			first, last := all[0], all[len(all)-1]
			return []sqlLookupTarget{{first.Name, first.Version}, {last.Name, last.Version}}
		}
	}
	return targets
}

func BenchmarkSQLIndexerGetStaticsAndArtifacts(b *testing.B) {
	// given
	folder := b.TempDir()
	dbPath := filepath.Join(folder, "test.db")
	db, err := database.NewFileSQLDB(database.FileSQLDBOptions{Path: dbPath})
	require.NoError(b, err)

	swapDbPath := filepath.Join(folder, "swap_test.db")
	swapDb, err := database.NewFileSQLDB(database.FileSQLDBOptions{Path: swapDbPath})
	require.NoError(b, err)

	options, err := CreateFakeIndexerOptions(db, swapDb)
	require.NoError(b, err)

	fs := PrepareFakeServer(b, benchtest.SearchIndexPath(b, defaultBenchmarkSearchIndexPath))
	defer fs.Stop()

	logger := util.NewTestLoggerLevel(zapcore.FatalLevel)

	ctx := context.Background()
	indexer := NewIndexer(logger, ClientNoAuth(fs), options)
	defer indexer.Close(ctx)

	err = indexer.Init(ctx)
	require.NoError(b, err)
	all, err := indexer.Get(ctx, &packages.GetOptions{SkipPackageData: true})
	require.NoError(b, err)
	require.NotEmpty(b, all, "the index should have packages to look up")
	loaded := len(all)

	// Mimic the calls of the static and artifacts handlers.
	targets := sqlLookupTargets(all)
	lookup := func(target sqlLookupTarget) (packages.Packages, error) {
		return indexer.Get(ctx, &packages.GetOptions{Filter: &packages.Filter{
			PackageName:    target.name,
			PackageVersion: target.version,
			Prerelease:     true,
			Experimental:   true,
		}, SkipPackageData: true})
	}
	// Measure lookups that find their package, not misses.
	for _, target := range targets {
		found, err := lookup(target)
		require.NoError(b, err)
		require.Len(b, found, 1, "the index should have %s-%s", target.name, target.version)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for range 2 {
			for _, target := range targets {
				if _, err := lookup(target); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	benchtest.ReportPackages(b, loaded)
}

// sqlIndexerPackageCount returns the number of packages in the index loaded by
// the indexer. Without a filter, Get returns all of them, and SkipPackageData
// avoids decoding their data.
func sqlIndexerPackageCount(b *testing.B, indexer *SQLIndexer) int {
	b.Helper()
	pkgs, err := indexer.Get(b.Context(), &packages.GetOptions{SkipPackageData: true})
	require.NoError(b, err)
	return len(pkgs)
}

func TestSQLGet_ListPackages(t *testing.T) {
	t.Parallel()

	// given
	// db, err := database.NewMemorySQLDB(database.MemorySQLDBOptions{Path: "main"})
	// require.NoError(t, err)

	// swapDb, err := database.NewMemorySQLDB(database.MemorySQLDBOptions{Path: "swap"})
	// require.NoError(t, err)
	folder := t.TempDir()
	dbPath := filepath.Join(folder, "test.db")
	db, err := database.NewFileSQLDB(database.FileSQLDBOptions{Path: dbPath})
	require.NoError(t, err)

	swapDbPath := filepath.Join(folder, "swap_test.db")
	swapDb, err := database.NewFileSQLDB(database.FileSQLDBOptions{Path: swapDbPath})
	require.NoError(t, err)

	options, err := CreateFakeIndexerOptions(db, swapDb)
	require.NoError(t, err)

	fs := PrepareFakeServer(t, "../../storage/testdata/search-index-all-full.json")
	t.Cleanup(fs.Stop)

	indexer := NewIndexer(util.NewTestLogger(), ClientNoAuth(fs), options)
	t.Cleanup(func() { indexer.Close(context.Background()) })

	err = indexer.Init(t.Context())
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
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			// when
			startTest := time.Now()
			foundPackages, err := indexer.Get(t.Context(), c.options)
			t.Logf("Elapsed time GET: %s", time.Since(startTest))
			// then
			require.NoError(t, err, "packages should be returned")
			assert.Len(t, foundPackages, c.expected, "number of packages should be equal to expected")
			if c.expectedName != "" {
				assert.Equal(t, c.expectedName, foundPackages[0].Name)
			}
			if c.expectedVersion != "" {
				assert.Equal(t, c.expectedVersion, foundPackages[0].Version)
			}
		})
	}
}

func TestSQLGet_IndexUpdated(t *testing.T) {
	t.Parallel()

	// given
	db, err := database.NewMemorySQLDB(database.MemorySQLDBOptions{Path: "main"})
	require.NoError(t, err)

	swapDb, err := database.NewMemorySQLDB(database.MemorySQLDBOptions{Path: "swap"})
	require.NoError(t, err)

	options, err := CreateFakeIndexerOptions(db, swapDb)
	require.NoError(t, err)

	fs := PrepareFakeServer(t, "../../storage/testdata/search-index-all-small.json")
	t.Cleanup(func() { fs.Stop() })

	storageClient := ClientNoAuth(fs)

	indexer := NewIndexer(util.NewTestLogger(), storageClient, options)
	t.Cleanup(func() { indexer.Close(context.Background()) })

	err = indexer.Init(t.Context())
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

	// when: index update is performed
	fs, indexer.storageClient = UpdateFakeServer(t, fs, "2", "../../storage/testdata/search-index-all-full.json")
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
	fs, indexer.storageClient = UpdateFakeServer(t, fs, "3", "../../storage/testdata/search-index-all-small.json")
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
	require.Equal(t, "1Password Events Reporting", *foundPackages[0].Title)

	// when: index update is performed updating some field of an existing package
	fs, indexer.storageClient = UpdateFakeServer(t, fs, "4", "../../storage/testdata/search-index-all-small-updated-fields.json")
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

func TestCreateDatabasePackage(t *testing.T) {
	t.Parallel()

	cases := []struct {
		title    string
		cursor   string
		pkgBytes []byte
		expected *database.Package
	}{
		{
			title: "package with minimum data",
			pkgBytes: []byte(`{
  "name": "mypackage",
  "version": "1.2.3",
  "format_version": "2.2.2",
  "type": "integration",
  "description": "My package description",
  "categories": ["cat1", "cat2"],
  "conditions": {
    "kibana": {
      "version": "^8.17.0"
	}
  }
}`),
			cursor: "1",
			expected: &database.Package{
				Cursor:                  "1",
				Name:                    "mypackage",
				Version:                 "1.2.3",
				VersionMajor:            1,
				VersionMinor:            2,
				VersionPatch:            3,
				KibanaVersion:           "^8.17.0",
				FormatVersion:           "2.2.2",
				FormatVersionMajorMinor: "2.2.0",
				Type:                    "integration",
				Path:                    "mypackage-1.2.3.zip",
				Data:                    []byte(`{"name":"mypackage","version":"1.2.3","description":"My package description","type":"integration","download":"","path":"","conditions":{"kibana":{"version":"^8.17.0"}},"categories":["cat1","cat2"],"format_version":"2.2.2"}`),
				BaseData:                []byte(`{"name":"mypackage","version":"1.2.3","description":"My package description","type":"integration","download":"","path":"","conditions":{"kibana":{"version":"^8.17.0"}},"categories":["cat1","cat2"]}`),
				Prerelease:              false,
			},
		},
		{
			title: "prerelease package",
			pkgBytes: []byte(`{
  "name": "mypackage",
  "version": "1.2.3-beta1",
  "format_version": "2.2.2",
  "type": "integration",
  "description": "My package description",
  "categories": ["cat1", "cat2"],
  "conditions": {
    "kibana": {
      "version": "^8.17.0"
	}
  }
}`),
			cursor: "1",
			expected: &database.Package{
				Cursor:                  "1",
				Name:                    "mypackage",
				Version:                 "1.2.3-beta1",
				VersionMajor:            1,
				VersionMinor:            2,
				VersionPatch:            3,
				VersionPrerelease:       "beta1",
				KibanaVersion:           "^8.17.0",
				FormatVersion:           "2.2.2",
				FormatVersionMajorMinor: "2.2.0",
				Type:                    "integration",
				Path:                    "mypackage-1.2.3-beta1.zip",
				Data:                    []byte(`{"name":"mypackage","version":"1.2.3-beta1","description":"My package description","type":"integration","download":"","path":"","conditions":{"kibana":{"version":"^8.17.0"}},"categories":["cat1","cat2"],"format_version":"2.2.2"}`),
				BaseData:                []byte(`{"name":"mypackage","version":"1.2.3-beta1","description":"My package description","type":"integration","download":"","path":"","conditions":{"kibana":{"version":"^8.17.0"}},"categories":["cat1","cat2"]}`),
				Prerelease:              true,
			},
		},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			// when
			pkg := &packages.Package{}
			err := json.Unmarshal(c.pkgBytes, pkg)
			require.NoError(t, err, "package should be unmarshalled")
			dbPkg, err := createDatabasePackage(pkg, c.cursor)
			require.NoError(t, err, "database package should be created")
			// then
			assert.Equal(t, c.expected, dbPkg)
		})
	}
}
