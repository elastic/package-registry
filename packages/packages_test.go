// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package packages

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/elastic/package-registry/archiver"
	"github.com/elastic/package-registry/internal/util"
)

// BenchmarkFilterApply measures Filter.Apply ("latest version per name" path).
// The inner O(N²) scan is replaced by an O(1) map lookup, so runtime should
// scale linearly with the number of packages instead of quadratically.
func BenchmarkFilterApply(b *testing.B) {
	for _, tc := range []struct {
		names    int // distinct package names
		versions int // versions per name
	}{
		{100, 5},
		{500, 5},
		{1000, 5},
		{2000, 5},
	} {
		pkgs := syntheticPackages(tc.names, tc.versions)
		f := Filter{AllVersions: false}

		b.Run(fmt.Sprintf("names=%d/versions=%d", tc.names, tc.versions), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				_, _ = f.Apply(b.Context(), pkgs)
			}
		})
	}
}

// BenchmarkFilterApplyAllVersions is the AllVersions=true path (no dedup map).
func BenchmarkFilterApplyAllVersions(b *testing.B) {
	pkgs := syntheticPackages(500, 5)
	f := Filter{AllVersions: true}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = f.Apply(b.Context(), pkgs)
	}
}

// BenchmarkLegacyApply measures the experimental=true path (legacyApply).
func BenchmarkLegacyApply(b *testing.B) {
	for _, tc := range []struct {
		names    int
		versions int
	}{
		{100, 5},
		{500, 5},
		{1000, 5},
	} {
		pkgs := syntheticPackages(tc.names, tc.versions)
		f := Filter{Experimental: true, AllVersions: false}

		b.Run(fmt.Sprintf("names=%d/versions=%d", tc.names, tc.versions), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				_ = f.legacyApply(b.Context(), pkgs)
			}
		})
	}
}

// BenchmarkFilterApplyKibanaVersion measures Filter.Apply with kibana.version on
// packages that, like in production, share a few distinct Kibana constraints
// that most package versions don't satisfy (see syntheticKibanaPackages).
func BenchmarkFilterApplyKibanaVersion(b *testing.B) {
	pkgs := syntheticKibanaPackages(500, 5)
	kibanaVersion := semver.MustParse("9.2.0")

	for _, tc := range []struct {
		name   string
		filter Filter
	}{
		{"latest", Filter{KibanaVersion: kibanaVersion}},
		{"all-versions", Filter{AllVersions: true, KibanaVersion: kibanaVersion}},
		{"legacy", Filter{Experimental: true, KibanaVersion: kibanaVersion}},
		{"legacy-all-versions", Filter{Experimental: true, AllVersions: true, KibanaVersion: kibanaVersion}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, _ = tc.filter.Apply(b.Context(), pkgs)
			}
		})
	}
}

// TestFilterApplyKibanaVersionAllocations checks that a request with
// kibana.version checks each distinct Kibana constraint once:
// Constraints.Check allocates on every failed check, and in the production
// index thousands of packages share a few hundred constraints. So the
// allocations of a request must not grow with the number of packages that
// share a constraint.
func TestFilterApplyKibanaVersionAllocations(t *testing.T) {
	kibanaVersion := semver.MustParse("9.2.0")
	// Packages with the same constraint, which kibanaVersion doesn't satisfy.
	sharingConstraint := func(n int) Packages {
		pkgs := make(Packages, 0, n)
		for i := range n {
			pkgs = append(pkgs, filterTestPackage{
				Name:          fmt.Sprintf("pkg-%04d", i),
				Version:       "1.0.0",
				Type:          "integration",
				KibanaVersion: "^8.0.0",
			}.Build())
		}
		return pkgs
	}

	for _, c := range []struct {
		name   string
		filter Filter
	}{
		{"latest versions", Filter{KibanaVersion: kibanaVersion}},
		{"all versions", Filter{AllVersions: true, KibanaVersion: kibanaVersion}},
		{"legacy", Filter{Experimental: true, KibanaVersion: kibanaVersion}},
		{"legacy all versions", Filter{Experimental: true, AllVersions: true, KibanaVersion: kibanaVersion}},
	} {
		t.Run(c.name, func(t *testing.T) {
			allocs := func(pkgs Packages) float64 {
				result, err := c.filter.Apply(t.Context(), pkgs)
				require.NoError(t, err)
				require.Empty(t, result, "no package must satisfy the constraint")

				return testing.AllocsPerRun(10, func() {
					_, _ = c.filter.Apply(t.Context(), pkgs)
				})
			}
			few := allocs(sharingConstraint(1000))
			many := allocs(sharingConstraint(2000))

			// Some allocations depend on the number of packages (the list
			// and the map built by Apply), but not one per package.
			assert.InDelta(t, few, many, 10,
				"allocations must not grow with the packages sharing a constraint: %v with 1000 packages, %v with 2000", few, many)
		})
	}
}

// TestFilterApplyKibanaVersionSameResult checks that filtering by kibana.version
// gives the same result as checking every package on its own with
// HasKibanaVersion, whatever the packages that share a constraint: results of
// constraint checks must never be reused for a different constraint or version.
func TestFilterApplyKibanaVersionSameResult(t *testing.T) {
	pkgs := Packages{
		// Constraints shared by several packages and versions.
		filterTestPackage{Name: "a", Version: "1.0.0", KibanaVersion: "^7.17.0 || ^8.0.0"}.Build(),
		filterTestPackage{Name: "a", Version: "1.1.0", KibanaVersion: "^8.19.0 || ^9.0.0"}.Build(),
		filterTestPackage{Name: "a", Version: "2.0.0", KibanaVersion: "^9.0.0-0"}.Build(),
		filterTestPackage{Name: "b", Version: "1.0.0", KibanaVersion: "^8.0.0"}.Build(),
		filterTestPackage{Name: "b", Version: "1.1.0", KibanaVersion: "^8.19.0 || ^9.0.0"}.Build(),
		filterTestPackage{Name: "c", Version: "1.0.0", KibanaVersion: "^7.17.0 || ^8.0.0"}.Build(),
		filterTestPackage{Name: "c", Version: "1.1.0", KibanaVersion: "^8.0.0"}.Build(),
		// Tilde, partial and wildcard constraints.
		filterTestPackage{Name: "d", Version: "1.0.0", KibanaVersion: "~9.2.0"}.Build(),
		filterTestPackage{Name: "d", Version: "1.1.0", KibanaVersion: ">=8.10"}.Build(),
		filterTestPackage{Name: "e", Version: "1.0.0", KibanaVersion: "9.x"}.Build(),
		filterTestPackage{Name: "e", Version: "1.1.0", KibanaVersion: "^9.0.0-0"}.Build(),
		// Without Kibana condition: they work with any version.
		filterTestPackage{Name: "f", Version: "1.0.0"}.Build(),
		filterTestPackage{Name: "f", Version: "1.1.0", KibanaVersion: "^8.0.0"}.Build(),
		filterTestPackage{Name: "g", Version: "1.0.0", Capabilities: []string{"security"}}.Build(),
	}

	for _, version := range []string{"7.17.0", "8.10.0", "9.2.0", "9.2.0-SNAPSHOT", "10.0.0"} {
		kibanaVersion := semver.MustParse(version)

		// Reference: the packages that work with this version, each checked
		// on its own.
		var compatible Packages
		for _, p := range pkgs {
			if p.HasKibanaVersion(kibanaVersion) {
				compatible = append(compatible, p)
			}
		}

		for _, c := range []struct {
			name   string
			filter Filter
		}{
			{"latest versions", Filter{}},
			{"all versions", Filter{AllVersions: true}},
			{"legacy", Filter{Experimental: true}},
			{"legacy all versions", Filter{Experimental: true, AllVersions: true}},
		} {
			t.Run(version+"/"+c.name, func(t *testing.T) {
				// The same filter without kibana.version, on the compatible
				// packages only.
				expected, err := c.filter.Apply(t.Context(), compatible)
				require.NoError(t, err)

				filter := c.filter
				filter.KibanaVersion = kibanaVersion
				result, err := filter.Apply(t.Context(), pkgs)
				require.NoError(t, err)

				assert.Equal(t, packageNameVersions(expected), packageNameVersions(result))
			})
		}
	}

	// The cases must exercise the rule for versions with prerelease: a
	// constraint excludes them unless it has a prerelease too.
	assert.True(t, pkgs[2].HasKibanaVersion(semver.MustParse("9.2.0-SNAPSHOT")), "^9.0.0-0 must accept 9.2.0-SNAPSHOT")
	assert.False(t, pkgs[1].HasKibanaVersion(semver.MustParse("9.2.0-SNAPSHOT")), "^8.19.0 || ^9.0.0 must not accept 9.2.0-SNAPSHOT")
}

// packageNameVersions returns name-version of each package, to compare lists
// of packages in assertions.
func packageNameVersions(pkgs Packages) []string {
	result := make([]string, 0, len(pkgs))
	for _, p := range pkgs {
		result = append(result, p.Name+"-"+p.Version)
	}
	return result
}

// syntheticPackages builds a slice of names*versions Package pointers with
// distinct names and ascending semver versions, simulating a realistic index.
func syntheticPackages(names, versions int) Packages {
	pkgs := make(Packages, 0, names*versions)
	for i := 0; i < names; i++ {
		for v := 0; v < versions; v++ {
			pkgs = append(pkgs, filterTestPackage{
				Name:    fmt.Sprintf("pkg-%04d", i),
				Version: fmt.Sprintf("1.%d.0", v),
				Type:    "integration",
			}.Build())
		}
	}
	return pkgs
}

// syntheticKibanaPackages is like syntheticPackages, with a Kibana constraint
// in every package, parsed for each package as the indexers do. As in the
// production index, many packages share a few distinct constraints (~50 here),
// and only the latest version of each package supports Kibana 9.x: every
// older version fails a check with a 9.x version.
func syntheticKibanaPackages(names, versions int) Packages {
	pkgs := make(Packages, 0, names*versions)
	for i := range names {
		for v := range versions {
			var kibana string
			switch {
			case v == versions-1:
				kibana = fmt.Sprintf("^8.%d.0 || ^9.0.0", i%19)
			case v%2 == 0:
				kibana = fmt.Sprintf("^7.%d.0", (i+v)%17)
			default:
				kibana = fmt.Sprintf("^7.17.0 || ^8.%d.0", (i+v)%17)
			}
			pkgs = append(pkgs, filterTestPackage{
				Name:          fmt.Sprintf("pkg-%04d", i),
				Version:       fmt.Sprintf("1.%d.0", v),
				Type:          "integration",
				KibanaVersion: kibana,
			}.Build())
		}
	}
	return pkgs
}

func BenchmarkInit(b *testing.B) {
	// given
	packagesBasePaths := []string{"../testdata/second_package_path", "../testdata/package"}

	testLogger := util.NewTestLoggerLevel(zapcore.FatalLevel)
	b.ResetTimer()
	fsOptions := FSIndexerOptions{
		Logger: testLogger,
	}
	for i := 0; i < b.N; i++ {
		zipIndexer := NewZipFileSystemIndexer(fsOptions, "../testdata/local-storage")
		dirIndexer := NewFileSystemIndexer(fsOptions, packagesBasePaths...)

		err := zipIndexer.Init(b.Context())
		require.NoError(b, err)

		err = dirIndexer.Init(b.Context())
		require.NoError(b, err)

		b.StopTimer()
		require.NoError(b, zipIndexer.Close(b.Context()))
		require.NoError(b, dirIndexer.Close(b.Context()))
		b.StartTimer()
	}
}

func TestPackagesFilter(t *testing.T) {
	filterTestPackages := []filterTestPackage{
		{
			Name:          "apache",
			Version:       "1.0.0-rc1",
			Release:       "beta",
			Type:          "integration",
			KibanaVersion: "^7.17.0 || ^8.0.0",
		},
		{
			Name:          "apache",
			Version:       "1.0.0",
			Release:       "ga",
			Type:          "integration",
			KibanaVersion: "^7.17.0 || ^8.0.0",
		},
		{
			Name:          "apache",
			Version:       "2.0.0-rc2",
			Type:          "integration",
			KibanaVersion: "^7.17.0 || ^8.0.0",
		},
		{
			Name:          "nginx",
			Version:       "1.0.0",
			Type:          "integration",
			KibanaVersion: "^7.17.0 || ^8.0.0",
		},
		{
			Name:          "nginx",
			Version:       "2.0.0",
			Type:          "integration",
			KibanaVersion: "^7.17.0 || ^8.0.0",
		},
		{
			Name:          "mysql",
			Version:       "0.9.0",
			Release:       "experimental",
			Type:          "integration",
			KibanaVersion: "^7.17.0 || ^8.0.0",
		},
		{
			Name:          "logstash",
			Version:       "1.1.0",
			Release:       "experimental",
			Type:          "integration",
			KibanaVersion: "^7.17.0 || ^8.0.0",
		},
		{
			Name:          "etcd",
			Version:       "1.0.0-rc1",
			Type:          "integration",
			KibanaVersion: "^8.0.0",
		},
		{
			Name:          "etcd",
			Version:       "1.0.0-rc2",
			Type:          "integration",
			KibanaVersion: "^8.0.0",
		},
		{
			Name:          "redisenterprise",
			Version:       "0.1.1",
			Release:       "beta",
			Type:          "integration",
			KibanaVersion: "^7.14.0 || ^8.0.0",
		},
		{
			Name:          "redisenterprise",
			Version:       "1.0.0",
			Type:          "integration",
			KibanaVersion: "^8.0.0",
		},
		{
			Name:         "obs_package",
			Version:      "1.1.0",
			Type:         "integration",
			Capabilities: []string{"observability"},
		},
		{
			Name:         "obs_sec_package",
			Version:      "1.0.0",
			Type:         "integration",
			Capabilities: []string{"observability", "security"},
		},
		{
			Name:         "obs_sec_package",
			Version:      "2.0.0-rc1",
			Type:         "integration",
			Capabilities: []string{"observability", "security"},
		},
		{
			Name:         "obs_sec_package",
			Version:      "2.0.0",
			Type:         "integration",
			Capabilities: []string{"observability", "security"},
		},
		{
			Name:         "obs_sec_uptime_package",
			Version:      "2.0.0",
			Type:         "integration",
			Capabilities: []string{"observability", "security", "uptime"},
		},
	}
	packages := buildFilterTestPackages(filterTestPackages)

	cases := []struct {
		Title    string
		Filter   Filter
		Expected []filterTestPackage
	}{
		{
			Title: "not matching package name",
			Filter: Filter{
				PackageName: "unknown",
			},
			Expected: []filterTestPackage{},
		},
		{
			Title: "not matching package version",
			Filter: Filter{
				PackageName:    "apache",
				PackageVersion: "1.2.3",
			},
			Expected: []filterTestPackage{},
		},
		{
			Title: "prerelease package with experimental release flag default search",
			Filter: Filter{
				PackageName: "mysql",
			},
			Expected: []filterTestPackage{},
		},
		{
			Title: "prerelease package with experimental release flag prerelease search",
			Filter: Filter{
				PackageName: "mysql",
				Prerelease:  true,
			},
			Expected: []filterTestPackage{
				{Name: "mysql", Version: "0.9.0"},
			},
		},
		{
			Title: "non-prerelease package with experimental release flag default search",
			Filter: Filter{
				PackageName: "logstash",
			},
			Expected: []filterTestPackage{
				// It is ok to don't return the following package, these cases
				// should be released without experimental flag as they have
				// GA versions. It would be returned in any case if
				// `prerelease=true` is used, as in the following test.
				// {Name: "logstash", Version: "1.1.0"}
			},
		},
		{
			Title: "non-prerelease package with experimental release flag prerelease search",
			Filter: Filter{
				PackageName: "logstash",
				Prerelease:  true,
			},
			Expected: []filterTestPackage{
				{Name: "logstash", Version: "1.1.0"},
			},
		},
		{
			Title: "not matching package version and all enabled",
			Filter: Filter{
				PackageName:    "apache",
				PackageVersion: "1.2.3",
				Prerelease:     true,
				AllVersions:    true,
			},
			Expected: []filterTestPackage{},
		},
		{
			Title:  "all packages",
			Filter: Filter{},
			Expected: []filterTestPackage{
				{Name: "apache", Version: "1.0.0"},
				{Name: "nginx", Version: "2.0.0"},
				{Name: "redisenterprise", Version: "1.0.0"},
				{Name: "obs_package", Version: "1.1.0"},
				{Name: "obs_sec_package", Version: "2.0.0"},
				{Name: "obs_sec_uptime_package", Version: "2.0.0"},
			},
		},
		{
			Title: "all packages and all versions",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
			},
			Expected: filterTestPackages,
		},
		{
			Title: "apache package default search",
			Filter: Filter{
				PackageName: "apache",
			},
			Expected: []filterTestPackage{
				{Name: "apache", Version: "1.0.0"},
			},
		},
		{
			Title: "apache package prerelease search",
			Filter: Filter{
				PackageName: "apache",
				Prerelease:  true,
			},
			Expected: []filterTestPackage{
				{Name: "apache", Version: "2.0.0-rc2"},
			},
		},
		{
			Title: "redisenterprise experimental search - future kibana",
			Filter: Filter{
				PackageName:   "redisenterprise",
				Prerelease:    true,
				KibanaVersion: semver.MustParse("8.7.0"),
			},
			Expected: []filterTestPackage{
				{Name: "redisenterprise", Version: "1.0.0"},
			},
		},
		{
			Title: "redisenterprise experimental search all versions - future kibana",
			Filter: Filter{
				PackageName:   "redisenterprise",
				Prerelease:    true,
				KibanaVersion: semver.MustParse("8.7.0"),
				AllVersions:   true,
			},
			Expected: []filterTestPackage{
				{Name: "redisenterprise", Version: "0.1.1"},
				{Name: "redisenterprise", Version: "1.0.0"},
			},
		},

		// Legacy Kibana, experimental is always true.
		{
			Title: "all packages and versions - legacy kibana",
			Filter: Filter{
				AllVersions:  true,
				Experimental: true,
			},
			Expected: removeFilterTestPackages(filterTestPackages,
				// Prerelease versions must be skipped if there are GA versions.
				// See: https://github.com/elastic/package-registry/pull/893
				filterTestPackage{Name: "apache", Version: "1.0.0-rc1"},
				filterTestPackage{Name: "apache", Version: "2.0.0-rc2"},
				filterTestPackage{Name: "obs_sec_package", Version: "2.0.0-rc1"},
				// Tech preview versions (major < 1) must be skipped if there are GA versions.
				filterTestPackage{Name: "redisenterprise", Version: "0.1.1"},
			),
		},
		{
			// Prerelease versions must be skipped if there are GA versions.
			// See: https://github.com/elastic/package-registry/pull/893
			Title: "apache package experimental search - legacy kibana",
			Filter: Filter{
				PackageName:  "apache",
				Experimental: true,
			},
			Expected: []filterTestPackage{
				{Name: "apache", Version: "1.0.0"},
			},
		},
		{
			// Prerelease versions must be skipped if there are GA versions.
			// See: https://github.com/elastic/package-registry/pull/893
			Title: "apache package experimental search all versions - legacy kibana",
			Filter: Filter{
				PackageName:  "apache",
				Experimental: true,
				AllVersions:  true,
			},
			Expected: []filterTestPackage{
				{Name: "apache", Version: "1.0.0"},
			},
		},
		{
			Title: "redisenterprise experimental search all versions - legacy kibana 7.14.0",
			Filter: Filter{
				PackageName:   "redisenterprise",
				Experimental:  true,
				KibanaVersion: semver.MustParse("7.14.0"),
				AllVersions:   true,
			},
			Expected: []filterTestPackage{
				// Only version available for 7.14 is 0.1.1, that is a prerelease.
				{Name: "redisenterprise", Version: "0.1.1"},
			},
		},
		{
			Title: "redisenterprise experimental search all versions - legacy kibana 8.5.0",
			Filter: Filter{
				PackageName:   "redisenterprise",
				Experimental:  true,
				KibanaVersion: semver.MustParse("8.5.0"),
				AllVersions:   true,
			},
			Expected: []filterTestPackage{
				// There are two versions available for 8.5, but we return only
				// the GA one to avoid exposing prereleases and tech previews to legacy kibanas.
				// See: https://github.com/elastic/package-registry/pull/893
				{Name: "redisenterprise", Version: "1.0.0"},
			},
		},
		{
			Title: "nginx package experimental search - legacy kibana",
			Filter: Filter{
				PackageName:  "nginx",
				Experimental: true,
			},
			Expected: []filterTestPackage{
				{Name: "nginx", Version: "2.0.0"},
			},
		},
		{
			Title: "nginx package experimental search all versions - legacy kibana",
			Filter: Filter{
				PackageName:  "nginx",
				Experimental: true,
				AllVersions:  true,
			},
			Expected: []filterTestPackage{
				{Name: "nginx", Version: "1.0.0"},
				{Name: "nginx", Version: "2.0.0"},
			},
		},
		{
			Title: "logstash package experimental search - legacy kibana",
			Filter: Filter{
				PackageName:  "logstash",
				Experimental: true,
			},
			Expected: []filterTestPackage{
				{Name: "logstash", Version: "1.1.0"},
			},
		},
		{
			Title: "mysql package experimental search - legacy kibana",
			Filter: Filter{
				PackageName:  "mysql",
				Experimental: true,
			},
			Expected: []filterTestPackage{
				{Name: "mysql", Version: "0.9.0"},
			},
		},
		{
			Title: "etcd package experimental search - legacy kibana",
			Filter: Filter{
				PackageName:  "etcd",
				Experimental: true,
			},
			Expected: []filterTestPackage{
				{Name: "etcd", Version: "1.0.0-rc2"},
			},
		},
		{
			Title: "etcd package experimental search all versions - legacy kibana",
			Filter: Filter{
				PackageName:  "etcd",
				Experimental: true,
				AllVersions:  true,
			},
			Expected: []filterTestPackage{
				{Name: "etcd", Version: "1.0.0-rc1"},
				{Name: "etcd", Version: "1.0.0-rc2"},
			},
		},
		{
			Title: "non existing capabilities search",
			Filter: Filter{
				Capabilities: []string{"no_match"},
			},
			Expected: []filterTestPackage{
				{Name: "apache", Version: "1.0.0"},
				{Name: "nginx", Version: "2.0.0"},
				{Name: "redisenterprise", Version: "1.0.0"},
			},
		},
		{
			Title: "observability capabilities search",
			Filter: Filter{
				Capabilities: []string{"observability"},
			},
			Expected: []filterTestPackage{
				{Name: "apache", Version: "1.0.0"},
				{Name: "nginx", Version: "2.0.0"},
				{Name: "redisenterprise", Version: "1.0.0"},
				{Name: "obs_package", Version: "1.1.0"},
			},
		},
		{
			Title: "observability and security capabilities search",
			Filter: Filter{
				Capabilities: []string{"observability", "security"},
			},
			Expected: []filterTestPackage{
				{Name: "apache", Version: "1.0.0"},
				{Name: "nginx", Version: "2.0.0"},
				{Name: "redisenterprise", Version: "1.0.0"},
				{Name: "obs_package", Version: "1.1.0"},
				{Name: "obs_sec_package", Version: "2.0.0"},
			},
		},
		{
			Title: "observability, security and uptime capabilities search - legacy kibana",
			Filter: Filter{
				Experimental: true,
				Capabilities: []string{"observability", "security", "uptime"},
			},
			Expected: []filterTestPackage{
				{Name: "apache", Version: "1.0.0"},
				{Name: "nginx", Version: "2.0.0"},
				{Name: "mysql", Version: "0.9.0"},
				{Name: "logstash", Version: "1.1.0"},
				{Name: "etcd", Version: "1.0.0-rc2"},
				{Name: "redisenterprise", Version: "1.0.0"},
				{Name: "obs_package", Version: "1.1.0"},
				{Name: "obs_sec_package", Version: "2.0.0"},
				{Name: "obs_sec_uptime_package", Version: "2.0.0"},
			},
		},
	}

	for _, c := range cases {
		t.Run(c.Title, func(t *testing.T) {
			result, err := c.Filter.Apply(t.Context(), packages)
			require.NoError(t, err)
			assertFilterPackagesResult(t, c.Expected, result)
		})
	}
}

func TestPackagesSpecMinMaxFilter(t *testing.T) {
	filterTestPackages := []filterTestPackage{
		{
			FormatVersion: "2.0.0",
			Name:          "apache",
			Version:       "1.0.0",
			Release:       "ga",
			Type:          "integration",
			KibanaVersion: "^7.17.0 || ^8.0.0",
		},
		{
			FormatVersion: "2.0.0",
			Name:          "apache",
			Version:       "2.0.0-rc2",
			Type:          "integration",
			KibanaVersion: "^7.17.0 || ^8.0.0",
		},
		{
			FormatVersion: "2.1.0",
			Name:          "nginx",
			Version:       "2.0.0",
			Type:          "integration",
			KibanaVersion: "^7.17.0 || ^8.0.0",
			DiscoveryFields: []string{
				"host.ip",
				"nginx.stubstatus.hostname",
			},
		},
		{
			FormatVersion: "1.0.0",
			Name:          "mysql",
			Version:       "0.9.0",
			Release:       "experimental",
			Type:          "integration",
			KibanaVersion: "^7.17.0 || ^8.0.0",
			DiscoveryFields: []string{
				"server.fqdn",
			},
		},
		{
			FormatVersion: "3.0.0",
			Name:          "logstash",
			Version:       "1.1.0",
			Release:       "experimental",
			Type:          "integration",
			KibanaVersion: "^7.17.0 || ^8.0.0",
		},
		{
			FormatVersion: "3.1.0",
			Name:          "logstash",
			Version:       "2.0.0",
			Type:          "integration",
			KibanaVersion: "^8.4.0",
		},
		{
			FormatVersion: "2.9.0",
			Name:          "etcd",
			Version:       "1.0.0-rc1",
			Type:          "integration",
			KibanaVersion: "^8.0.0",
		},
		{
			FormatVersion: "2.9.0",
			Name:          "etcd",
			Version:       "1.0.0-rc2",
			Type:          "integration",
			KibanaVersion: "^8.0.0",
		},
		{
			FormatVersion: "2.9.0",
			Name:          "redisenterprise",
			Version:       "0.1.1",
			Release:       "beta",
			Type:          "integration",
			KibanaVersion: "^7.14.0 || ^8.0.0",
		},
		{
			FormatVersion: "3.5.0",
			Name:          "redisenterprise",
			Version:       "1.0.0",
			Type:          "integration",
			KibanaVersion: "^8.0.0",
		},
		{
			FormatVersion: "3.6.0",
			Name:          "redisenterprise",
			Version:       "1.1.0",
			Type:          "integration",
			KibanaVersion: "^8.5.0",
		},
		{
			FormatVersion: "3.6.1",
			Name:          "redisenterprise",
			Version:       "1.1.1",
			Type:          "integration",
			KibanaVersion: "^8.5.0",
			DiscoveryFields: []string{
				"redis.cluster.name",
			},
			DiscoveryDatasets: []string{
				"redisenterprise.cluster",
				"redisenterprise.database",
			},
		},
	}
	packages := buildFilterTestPackages(filterTestPackages)

	cases := []struct {
		Title    string
		Filter   Filter
		Expected []filterTestPackage
	}{
		{
			Title: "all packages",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
				SpecMin:     semver.MustParse("0.0"),
				SpecMax:     semver.MustParse("5.0"),
			},
			Expected: filterTestPackages,
		},
		{
			Title: "no packages match spec",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
				SpecMin:     semver.MustParse("5.0"),
				SpecMax:     semver.MustParse("6.0"),
			},
			Expected: []filterTestPackage{},
		},
		{
			Title: "use min and max spec to filter packages",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
				SpecMin:     semver.MustParse("2.2"),
				SpecMax:     semver.MustParse("3.6"),
			},
			Expected: []filterTestPackage{
				{Name: "logstash", Version: "1.1.0"},
				{Name: "logstash", Version: "2.0.0"},
				{Name: "etcd", Version: "1.0.0-rc1"},
				{Name: "etcd", Version: "1.0.0-rc2"},
				{Name: "redisenterprise", Version: "0.1.1"},
				{Name: "redisenterprise", Version: "1.0.0"},
				{Name: "redisenterprise", Version: "1.1.0"},
				{Name: "redisenterprise", Version: "1.1.1"},
			},
		},
		{
			Title: "use spec and kibana.version to filter packages",
			Filter: Filter{
				AllVersions:   true,
				Prerelease:    true,
				KibanaVersion: semver.MustParse("8.1.0"),
				SpecMin:       semver.MustParse("2.2"),
				SpecMax:       semver.MustParse("3.6"),
			},
			Expected: []filterTestPackage{
				{Name: "logstash", Version: "1.1.0"},
				{Name: "etcd", Version: "1.0.0-rc1"},
				{Name: "etcd", Version: "1.0.0-rc2"},
				{Name: "redisenterprise", Version: "0.1.1"},
				{Name: "redisenterprise", Version: "1.0.0"},
			},
		},
		{
			Title: "use max spec to filter packages with no Kibana version and no min spec",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
				SpecMax:     semver.MustParse("3.0"),
			},
			Expected: []filterTestPackage{
				{Name: "apache", Version: "1.0.0"},
				{Name: "apache", Version: "2.0.0-rc2"},
				{Name: "nginx", Version: "2.0.0"},
				{Name: "mysql", Version: "0.9.0"},
				{Name: "logstash", Version: "1.1.0"},
				{Name: "etcd", Version: "1.0.0-rc1"},
				{Name: "etcd", Version: "1.0.0-rc2"},
				{Name: "redisenterprise", Version: "0.1.1"},
			},
		},
		{
			Title: "use just max spec to filter packages with Kibana version",
			Filter: Filter{
				AllVersions:   true,
				Prerelease:    true,
				KibanaVersion: semver.MustParse("7.17.0"),
				SpecMax:       semver.MustParse("3.0"),
			},
			Expected: []filterTestPackage{
				{Name: "apache", Version: "1.0.0"},
				{Name: "apache", Version: "2.0.0-rc2"},
				{Name: "nginx", Version: "2.0.0"},
				{Name: "mysql", Version: "0.9.0"},
				{Name: "logstash", Version: "1.1.0"},
				{Name: "redisenterprise", Version: "0.1.1"},
			},
		},
		{
			Title: "use just min spec to filter packages",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
				SpecMin:     semver.MustParse("3.0"),
			},
			Expected: []filterTestPackage{
				{Name: "logstash", Version: "1.1.0"},
				{Name: "logstash", Version: "2.0.0"},
				{Name: "redisenterprise", Version: "1.0.0"},
				{Name: "redisenterprise", Version: "1.1.0"},
				{Name: "redisenterprise", Version: "1.1.1"},
			},
		},
		{
			Title: "use just min spec to filter packages with kibana version",
			Filter: Filter{
				AllVersions:   true,
				Prerelease:    true,
				KibanaVersion: semver.MustParse("8.1.0"),
				SpecMin:       semver.MustParse("3.0"),
			},
			Expected: []filterTestPackage{
				{Name: "logstash", Version: "1.1.0"},
				{Name: "redisenterprise", Version: "1.0.0"},
			},
		},
		{
			Title: "use fields discovery filter that no packages match",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
				Discovery:   mustBuildDiscoveryFilter([]string{"fields:apache.status.total_bytes"}),
			},
			Expected: []filterTestPackage{},
		},
		{
			Title: "use fields discovery filter for the nginx package",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
				Discovery:   mustBuildDiscoveryFilter([]string{"fields:host.ip,nginx.stubstatus.hostname"}),
			},
			Expected: []filterTestPackage{
				{Name: "nginx", Version: "2.0.0"},
			},
		},
		{
			Title: "use fields discovery filter for the nginx package with more query parameters",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
				Discovery:   mustBuildDiscoveryFilter([]string{"fields:nginx.stubstatus.hostname,host.ip,other"}),
			},
			Expected: []filterTestPackage{
				{Name: "nginx", Version: "2.0.0"},
			},
		},
		{
			Title: "use fields discovery filter with no value and no matching any package",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
				Discovery:   mustBuildDiscoveryFilter([]string{"fields:event.dataset"}),
			},
			Expected: []filterTestPackage{},
		},
		{
			Title: "use datasets discovery filter with all redisenterprise datasets",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
				Discovery:   mustBuildDiscoveryFilter([]string{"datasets:redisenterprise.cluster,redisenterprise.database"}),
			},
			Expected: []filterTestPackage{
				{Name: "redisenterprise", Version: "1.1.1"},
			},
		},
		{
			Title: "use datasets discovery filter with just one redisenterprise dataset",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
				Discovery:   mustBuildDiscoveryFilter([]string{"datasets:redisenterprise.cluster"}),
			},
			Expected: []filterTestPackage{
				{Name: "redisenterprise", Version: "1.1.1"},
			},
		},
		{
			Title: "use discovery filter with datasets and fields matching both",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
				Discovery: mustBuildDiscoveryFilter([]string{
					"datasets:redisenterprise.cluster",
					"fields:redis.cluster.name",
				}),
			},
			Expected: []filterTestPackage{
				{Name: "redisenterprise", Version: "1.1.1"},
			},
		},
		{
			Title: "use discovery filter with datasets and fields but not matching both",
			Filter: Filter{
				AllVersions: true,
				Prerelease:  true,
				Discovery: mustBuildDiscoveryFilter([]string{
					"datasets:redisenterprise.cluster",
					"fields:redis.host.name",
				}),
			},
			Expected: []filterTestPackage{},
		},
	}

	for _, c := range cases {
		t.Run(c.Title, func(t *testing.T) {
			result, err := c.Filter.Apply(t.Context(), packages)
			require.NoError(t, err)
			assertFilterPackagesResult(t, c.Expected, result)
		})
	}
}

func TestFileSystemIndexer_watchPackageFileSystem(t *testing.T) {
	t.Run("context cancellation stops watcher", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ValidationDisabled = true

		tmpDir := t.TempDir()
		logger := zap.NewNop()

		indexer := NewFileSystemIndexer(FSIndexerOptions{
			Logger:             logger,
			EnablePathsWatcher: true,
		}, tmpDir)

		indexer.packageList = make(Packages, 0)

		done := make(chan struct{})
		go func() {
			indexer.watchPackageFileSystem(ctx)
			close(done)
		}()

		// Cancel context and verify watcher stops
		cancel()

		select {
		case <-done:
			// Success - watcher stopped
		case <-time.After(2 * time.Second):
			t.Fatal("watcher did not stop after context cancellation")
		}
	})

	t.Run("file indexer debouncing filesystem events", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		ValidationDisabled = true
		tmpDir := t.TempDir()
		logger := zap.NewNop()

		indexer := NewFileSystemIndexer(FSIndexerOptions{
			Logger:             logger,
			EnablePathsWatcher: true,
		}, tmpDir)

		indexer.packageList = make(Packages, 0)

		done := make(chan struct{})
		go func() {
			indexer.watchPackageFileSystem(ctx)
			close(done)
		}()

		// Give watcher time to initialize
		time.Sleep(100 * time.Millisecond)

		for i := 0; i < 25; i++ {
			createMockPackage(t, tmpDir, fmt.Sprintf("mypackage%d", i))
		}

		// Wait for debounce period plus buffer
		time.Sleep(1500 * time.Millisecond)

		cancel()
		<-done

		assert.Len(t, indexer.packageList, 25)
	})

	t.Run("zip indexer debouncing filesystem events", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		ValidationDisabled = true
		tmpDir := t.TempDir()
		logger := zap.NewNop()

		indexer := NewZipFileSystemIndexer(FSIndexerOptions{
			Logger:             logger,
			EnablePathsWatcher: true,
		}, tmpDir)

		indexer.packageList = make(Packages, 0)

		done := make(chan struct{})
		go func() {
			indexer.watchPackageFileSystem(ctx)
			close(done)
		}()

		// Give watcher time to initialize
		time.Sleep(100 * time.Millisecond)

		for i := 0; i < 25; i++ {
			path := createMockZipPackage(t, tmpDir, fmt.Sprintf("mypackage%d", i))
			defer func() {
				err := os.Remove(path)
				require.NoError(t, err)
			}()
		}

		// Wait for debounce period plus buffer
		time.Sleep(1500 * time.Millisecond)

		cancel()
		<-done

		assert.Len(t, indexer.packageList, 25)
	})

	t.Run("zip indexer ignores non-zip files", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ValidationDisabled = true

		tmpDir := t.TempDir()
		logger := zap.NewNop()

		indexer := NewZipFileSystemIndexer(FSIndexerOptions{
			Logger:             logger,
			EnablePathsWatcher: true,
		}, tmpDir)

		indexer.packageList = make(Packages, 0)

		done := make(chan struct{})
		go func() {
			indexer.watchPackageFileSystem(ctx)
			close(done)
		}()

		time.Sleep(100 * time.Millisecond)

		// Create non-zip file (should be ignored by zip indexer)
		createMockPackage(t, tmpDir, "mypackage")
		time.Sleep(1500 * time.Millisecond)
		assert.Empty(t, indexer.packageList)

		path := createMockZipPackage(t, tmpDir, "mypackage")
		defer func() {
			err := os.Remove(path)
			require.NoError(t, err)
		}()
		time.Sleep(1500 * time.Millisecond)

		cancel()
		<-done

		assert.Len(t, indexer.packageList, 1)
	})

	t.Run("file system indexer ignores zip files", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ValidationDisabled = true

		tmpDir := t.TempDir()
		logger := zap.NewNop()

		indexer := NewFileSystemIndexer(FSIndexerOptions{
			Logger:             logger,
			EnablePathsWatcher: true,
		}, tmpDir)

		indexer.packageList = make(Packages, 0)

		done := make(chan struct{})
		go func() {
			indexer.watchPackageFileSystem(ctx)
			close(done)
		}()

		time.Sleep(100 * time.Millisecond)

		// Create zip file (should be ignored by regular file system indexer)
		path := createMockZipPackage(t, tmpDir, "mypackage")
		defer func() {
			err := os.Remove(path)
			require.NoError(t, err)
		}()
		time.Sleep(1500 * time.Millisecond)
		assert.Empty(t, indexer.packageList)

		createMockPackage(t, tmpDir, "mypackage")
		time.Sleep(1500 * time.Millisecond)

		cancel()
		<-done

		assert.Len(t, indexer.packageList, 1)
	})
}

func TestRequireSignatures(t *testing.T) {
	logger := zap.NewNop()

	t.Run("FileSystemIndexer fails when RequireSignatures=true and no sig file", func(t *testing.T) {
		ValidationDisabled = true
		tmpDir := t.TempDir()
		createMockPackage(t, tmpDir, "mypkg")

		indexer := NewFileSystemIndexer(FSIndexerOptions{
			Logger:            logger,
			RequireSignatures: true,
		}, tmpDir)

		err := indexer.Init(context.Background())
		require.ErrorContains(t, err, "mypkg-1.0.0")
		require.ErrorContains(t, err, "missing a required signature file")
	})

	t.Run("FileSystemIndexer succeeds when RequireSignatures=true and sig file present", func(t *testing.T) {
		ValidationDisabled = true
		tmpDir := t.TempDir()
		createMockPackage(t, tmpDir, "mypkg")
		createMockSignatureFile(t, filepath.Join(tmpDir, "mypkg", "1.0.0"))

		indexer := NewFileSystemIndexer(FSIndexerOptions{
			Logger:            logger,
			RequireSignatures: true,
		}, tmpDir)

		err := indexer.Init(context.Background())
		require.NoError(t, err)

		pkgs, err := indexer.Get(context.Background(), nil)
		require.NoError(t, err)
		assert.Len(t, pkgs, 1)
	})

	t.Run("FileSystemIndexer succeeds when RequireSignatures=false and no sig file", func(t *testing.T) {
		ValidationDisabled = true
		tmpDir := t.TempDir()
		createMockPackage(t, tmpDir, "mypkg")

		indexer := NewFileSystemIndexer(FSIndexerOptions{
			Logger:            logger,
			RequireSignatures: false,
		}, tmpDir)

		err := indexer.Init(context.Background())
		require.NoError(t, err)

		pkgs, err := indexer.Get(context.Background(), nil)
		require.NoError(t, err)
		assert.Len(t, pkgs, 1)
	})

	t.Run("ZipFileSystemIndexer fails when RequireSignatures=true and no sig file", func(t *testing.T) {
		ValidationDisabled = true
		tmpDir := t.TempDir()
		createMockZipPackage(t, tmpDir, "mypkg")

		indexer := NewZipFileSystemIndexer(FSIndexerOptions{
			Logger:            logger,
			RequireSignatures: true,
		}, tmpDir)

		err := indexer.Init(context.Background())
		require.ErrorContains(t, err, "mypkg-1.0.0")
		require.ErrorContains(t, err, "missing a required signature file")
	})

	t.Run("ZipFileSystemIndexer succeeds when RequireSignatures=true and sig file present", func(t *testing.T) {
		ValidationDisabled = true
		tmpDir := t.TempDir()
		zipPath := createMockZipPackage(t, tmpDir, "mypkg")
		createMockSignatureFile(t, zipPath)

		indexer := NewZipFileSystemIndexer(FSIndexerOptions{
			Logger:            logger,
			RequireSignatures: true,
		}, tmpDir)

		err := indexer.Init(context.Background())
		require.NoError(t, err)

		pkgs, err := indexer.Get(context.Background(), nil)
		require.NoError(t, err)
		assert.Len(t, pkgs, 1)
	})

	t.Run("ZipFileSystemIndexer succeeds when RequireSignatures=false and no sig file", func(t *testing.T) {
		ValidationDisabled = true
		tmpDir := t.TempDir()
		createMockZipPackage(t, tmpDir, "mypkg")

		indexer := NewZipFileSystemIndexer(FSIndexerOptions{
			Logger:            logger,
			RequireSignatures: false,
		}, tmpDir)

		err := indexer.Init(context.Background())
		require.NoError(t, err)

		pkgs, err := indexer.Get(context.Background(), nil)
		require.NoError(t, err)
		assert.Len(t, pkgs, 1)
	})
}

func createMockSignatureFile(t *testing.T, basePath string) {
	t.Helper()
	err := os.WriteFile(basePath+".sig", []byte("mock signature"), 0644)
	require.NoError(t, err)
}

func createMockPackage(t *testing.T, dest, pkgName string) {
	t.Helper()

	pkgDir := filepath.Join(dest, pkgName, "1.0.0")
	err := os.MkdirAll(pkgDir, 0755)
	require.NoError(t, err)

	manifestContent := `name: ` + pkgName + `
version: 1.0.0
type: integration
format_version: 1.0.0
`
	err = os.WriteFile(filepath.Join(pkgDir, "manifest.yml"), []byte(manifestContent), 0644)
	require.NoError(t, err)

	docsDir := filepath.Join(pkgDir, "docs")
	err = os.MkdirAll(docsDir, 0755)
	require.NoError(t, err)

	err = os.WriteFile(filepath.Join(docsDir, "README.md"), []byte("# My Package\nThis is a test package."), 0644)
	require.NoError(t, err)
}

func createMockZipPackage(t *testing.T, dest, pkgName string) string {
	t.Helper()

	tmpMockFSDir := t.TempDir()
	createMockPackage(t, tmpMockFSDir, pkgName)

	zipFilepath := filepath.Join(dest, pkgName+"-1.0.0.zip")
	file, err := os.Create(zipFilepath)
	require.NoError(t, err)

	err = archiver.ArchivePackage(file, archiver.PackageProperties{
		Name:    pkgName,
		Version: "1.0.0",
		Path:    filepath.Join(tmpMockFSDir, pkgName, "1.0.0"),
	})
	require.NoError(t, err)

	err = file.Close()
	require.NoError(t, err)

	return zipFilepath
}

func mustBuildDiscoveryFilter(filters []string) discoveryFilters {
	discoveryFilters := make([]*discoveryFilter, 0, len(filters))
	for _, filter := range filters {
		if filter == "" {
			panic("discovery filter cannot be empty")
		}
		f, err := NewDiscoveryFilter(filter)
		if err != nil {
			panic(err)
		}
		discoveryFilters = append(discoveryFilters, f)
	}
	return discoveryFilters
}

type filterTestPackage struct {
	FormatVersion     string
	Name              string
	Version           string
	Release           string
	Type              string
	KibanaVersion     string
	Capabilities      []string
	DiscoveryFields   []string
	DiscoveryDatasets []string
}

func (p filterTestPackage) Build() *Package {
	var build Package
	build.Name = p.Name
	build.Version = p.Version
	build.versionSemVer = semver.MustParse(p.Version)
	build.FormatVersion = p.FormatVersion
	if p.FormatVersion == "" {
		// set a default format_spec version for tests
		build.FormatVersion = "1.0.0"
	}

	build.Release = p.Release
	build.Type = p.Type

	if p.KibanaVersion != "" {
		constraints, err := semver.NewConstraint(p.KibanaVersion)
		if err != nil {
			panic(err)
		}
		build.Conditions = &Conditions{
			Kibana: &KibanaConditions{
				Version:    p.KibanaVersion,
				constraint: constraints,
			},
		}
	}
	if p.Capabilities != nil {
		elasticConditions := ElasticConditions{
			Capabilities: p.Capabilities,
		}
		if build.Conditions != nil {
			build.Conditions.Elastic = &elasticConditions
		} else {
			build.Conditions = &Conditions{
				Elastic: &elasticConditions,
			}
		}
	}

	for _, parameter := range p.DiscoveryFields {
		if build.Discovery == nil {
			build.Discovery = &Discovery{}
		}
		filterField := newDiscoveryFilterField(parameter)
		build.Discovery.Fields = append(build.Discovery.Fields, filterField)
	}

	for _, parameter := range p.DiscoveryDatasets {
		if build.Discovery == nil {
			build.Discovery = &Discovery{}
		}
		filterDataset := newDiscoveryFilterDataset(parameter)
		build.Discovery.Datasets = append(build.Discovery.Datasets, filterDataset)
	}

	// set spec semver.Version variables
	build.setRuntimeFields()
	return &build
}

func (p filterTestPackage) Instances(i *Package) bool {
	if p.Name != i.Name {
		return false
	}
	if p.Version != i.Version {
		return false
	}
	return true
}

func (p filterTestPackage) String() string {
	return p.Name + "-" + p.Version
}

func buildFilterTestPackages(testPackages []filterTestPackage) Packages {
	packages := make(Packages, len(testPackages))
	for i, p := range testPackages {
		packages[i] = p.Build()
	}
	return packages
}

func removeFilterTestPackages(testPackages []filterTestPackage, remove ...filterTestPackage) []filterTestPackage {
	var filtered []filterTestPackage
	for _, tp := range testPackages {
		found := false
		for _, rp := range remove {
			if rp.Name == tp.Name && rp.Version == tp.Version {
				found = true
				break
			}
		}
		if !found {
			filtered = append(filtered, tp)
		}
	}
	return filtered
}

func assertFilterPackagesResult(t *testing.T, expected []filterTestPackage, found Packages) {
	t.Helper()

	if len(expected) != len(found) {
		t.Errorf("expected %d packages, found %d", len(expected), len(found))
	}
	for _, e := range expected {
		ok := false
		for _, f := range found {
			if e.Instances(f) {
				ok = true
				break
			}
		}
		if !ok {
			t.Errorf("expected package %s not found", e)
		}
	}

	if t.Failed() {
		t.Log("Packages found:")
		for _, p := range found {
			t.Logf("- %s-%s", p.Name, p.Version)
		}
	}
}

func strPtr(s string) *string { return &s }

func TestPackagesSort(t *testing.T) {
	t.Run("sorts by name alphabetically", func(t *testing.T) {
		pkgs := Packages{
			{BasePackage: BasePackage{Name: "c_pkg", Title: strPtr("Apple Integration"), Version: "1.0.0"}},
			{BasePackage: BasePackage{Name: "a_pkg", Title: strPtr("Zebra Integration"), Version: "1.0.0"}},
			{BasePackage: BasePackage{Name: "b_pkg", Title: strPtr("Mango Integration"), Version: "1.0.0"}},
		}
		sort.Sort(pkgs)
		assert.Equal(t, "a_pkg", pkgs[0].Name)
		assert.Equal(t, "b_pkg", pkgs[1].Name)
		assert.Equal(t, "c_pkg", pkgs[2].Name)
	})

	t.Run("sorts by semver version when names are equal", func(t *testing.T) {
		pkgs := Packages{
			{BasePackage: BasePackage{Name: "security_detection_engine", Title: strPtr("Prebuilt Security Detection Rules"), Version: "8.19.15"}},
			{BasePackage: BasePackage{Name: "security_detection_engine", Title: strPtr("Prebuilt Security Detection Rules"), Version: "8.19.2"}},
			{BasePackage: BasePackage{Name: "security_detection_engine", Title: strPtr("Prebuilt Security Detection Rules"), Version: "8.2.1"}},
			{BasePackage: BasePackage{Name: "security_detection_engine", Title: strPtr("Prebuilt Security Detection Rules"), Version: "1.0.1"}},
			{BasePackage: BasePackage{Name: "security_detection_engine", Title: strPtr("Prebuilt Security Detection Rules"), Version: "8.19.9"}},
		}
		sort.Sort(pkgs)
		versions := make([]string, len(pkgs))
		for i, p := range pkgs {
			versions[i] = p.Version
		}
		assert.Equal(t, []string{"1.0.1", "8.2.1", "8.19.2", "8.19.9", "8.19.15"}, versions)
	})

	t.Run("sorts by name first, then version within same name", func(t *testing.T) {
		pkgs := Packages{
			{BasePackage: BasePackage{Name: "b_pkg", Title: strPtr("Beta"), Version: "2.0.0"}},
			{BasePackage: BasePackage{Name: "a_pkg", Title: strPtr("Alpha"), Version: "1.0.0"}},
			{BasePackage: BasePackage{Name: "b_pkg", Title: strPtr("Beta"), Version: "10.0.0"}},
			{BasePackage: BasePackage{Name: "a_pkg", Title: strPtr("Alpha"), Version: "9.0.0"}},
		}
		sort.Sort(pkgs)
		assert.Equal(t, "a_pkg", pkgs[0].Name)
		assert.Equal(t, "1.0.0", pkgs[0].Version)
		assert.Equal(t, "a_pkg", pkgs[1].Name)
		assert.Equal(t, "9.0.0", pkgs[1].Version)
		assert.Equal(t, "b_pkg", pkgs[2].Name)
		assert.Equal(t, "2.0.0", pkgs[2].Version)
		assert.Equal(t, "b_pkg", pkgs[3].Name)
		assert.Equal(t, "10.0.0", pkgs[3].Version)
	})
}

func TestPackagesSortVersionOrder(t *testing.T) {
	cases := []struct {
		title string
		// versions in the expected order.
		versions []string
		// notStrictSemver is set when the versions aren't strict semver: a
		// package can't be loaded with them, so only the packages without a
		// parsed version (the fallback of Less) are checked.
		notStrictSemver bool
	}{
		{title: "releases in numeric order", versions: []string{"1.2.0", "1.10.0", "2.0.0"}},
		{title: "pre-releases before their release", versions: []string{"1.0.0-beta1", "1.0.0-rc1", "1.0.0"}},
		{title: "numeric pre-release parts in numeric order", versions: []string{"1.0.0-beta.2", "1.0.0-beta.10", "1.0.0"}},
		{title: "loose semver in numeric order", versions: []string{"1.2", "1.10"}, notStrictSemver: true},
		{title: "not semver in string order", versions: []string{"a-version", "b-version"}, notStrictSemver: true},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			// sortVersions sorts packages built with newPackage from the
			// versions in reverse order, and returns their versions.
			sortVersions := func(newPackage func(version string) *Package) []string {
				var pkgs Packages
				for _, v := range slices.Backward(c.versions) {
					pkgs = append(pkgs, newPackage(v))
				}
				sort.Sort(pkgs)
				return packageVersions(pkgs)
			}

			if !c.notStrictSemver {
				loaded := func(v string) *Package { return loadedPackage(t, "apache", v) }
				assert.Equal(t, c.versions, sortVersions(loaded), "loaded packages")
			}
			notParsed := func(v string) *Package { return &Package{BasePackage: BasePackage{Name: "apache", Version: v}} }
			assert.Equal(t, c.versions, sortVersions(notParsed), "packages without a parsed version")
		})
	}

	t.Run("only one package with a parsed version", func(t *testing.T) {
		pkgs := Packages{
			loadedPackage(t, "apache", "1.10.0"),
			{BasePackage: BasePackage{Name: "apache", Version: "1.2.0"}},
		}
		sort.Sort(pkgs)
		assert.Equal(t, []string{"1.2.0", "1.10.0"}, packageVersions(pkgs))
	})
}

func TestPackagesLessReusesParsedVersions(t *testing.T) {
	pkgs := Packages{loadedPackage(t, "apache", "1.10.0"), loadedPackage(t, "apache", "1.2.0")}
	allocs := testing.AllocsPerRun(10, func() { _ = pkgs.Less(0, 1) })
	assert.Zero(t, allocs, "comparing loaded packages should use their parsed versions instead of parsing them again")
}

// loadedPackage returns a package decoded from JSON, as the storage indexers
// load them, so its runtime fields, such as the parsed version, are set.
func loadedPackage(t testing.TB, name, version string) *Package {
	t.Helper()
	var p Package
	err := json.Unmarshal(fmt.Appendf(nil, `{"name": %q, "version": %q}`, name, version), &p)
	require.NoError(t, err)
	require.NotNil(t, p.versionSemVer)
	return &p
}

func packageVersions(pkgs Packages) []string {
	versions := make([]string, len(pkgs))
	for i, p := range pkgs {
		versions[i] = p.Version
	}
	return versions
}
