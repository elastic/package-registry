// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package main

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/elastic/package-registry/internal/benchtest"
	internalStorage "github.com/elastic/package-registry/internal/storage"
	"github.com/elastic/package-registry/internal/util"
	"github.com/elastic/package-registry/packages"
	"github.com/elastic/package-registry/storage"
)

// defaultBenchmarkSearchIndexPath is the search index BenchmarkResponseOutput
// uses unless EPR_BENCHMARK_INDEX names another one.
const defaultBenchmarkSearchIndexPath = "storage/testdata/search-index-all-full.json"

// responseOutput builds the body of a response from an input prepared
// beforehand, as a handler does after indexer.Get returns.
type responseOutput func(ctx context.Context) ([]byte, error)

type responseOutputCase struct {
	name string
	// prepare builds the input of the case with the same steps as its handler,
	// up to indexer.Get included, and returns the work left to build the body.
	prepare func(tb testing.TB, indexer Indexer) responseOutput
}

// responseOutputCases are representative requests, based on those Kibana
// sends, plus the extremes of response size. Every query must match packages
// in the default fixture and in a production index.
var responseOutputCases = []responseOutputCase{
	{"search/default", searchOutput("")},
	{"search/kibana", searchOutput("prerelease=true&kibana.version=9.2.0&spec.min=2.3&spec.max=3.5")},
	{"search/capabilities", searchOutput("prerelease=true&capabilities=observability,security")},
	{"search/type-content", searchOutput("type=content&prerelease=true")},
	{"search/package", searchOutput("package=system&prerelease=true")},
	{"search/all", searchOutput("all=true&prerelease=true")},
	{"categories/kibana", categoriesOutput("prerelease=true&kibana.version=9.2.0")},
	{"categories/policy-templates", categoriesOutput("prerelease=true&include_policy_templates=true")},
	{"package/aws", packageIndexOutput("aws")},
	{"package/system", packageIndexOutput("system")},
}

// BenchmarkResponseOutput measures what the /search, /categories and package
// index handlers do between indexer.Get returning and the response body being
// ready: mostly encoding it as JSON. indexer.Get itself is measured by the
// indexer benchmarks. The index is loaded once, from benchmarkSearchIndexPath.
func BenchmarkResponseOutput(b *testing.B) {
	indexer, loaded := newResponseBenchmarkIndexer(b)

	for _, c := range responseOutputCases {
		b.Run(c.name, func(b *testing.B) {
			output := c.prepare(b, indexer)
			ctx := b.Context()

			var size int
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				body, err := output(ctx)
				if err != nil {
					b.Fatal(err)
				}
				size = len(body)
			}
			b.SetBytes(int64(size))
			benchtest.ReportPackages(b, loaded)
		})
	}
}

// newResponseBenchmarkIndexer loads the search index named by
// EPR_BENCHMARK_INDEX, or defaultBenchmarkSearchIndexPath, with the in-memory
// storage indexer, so packages get the same processing after loading as in
// production. It returns the indexer and the number of packages loaded.
func newResponseBenchmarkIndexer(tb testing.TB) (Indexer, int) {
	tb.Helper()
	indexPath, err := benchtest.SearchIndexPath(defaultBenchmarkSearchIndexPath)
	require.NoError(tb, err)

	fs := internalStorage.PrepareFakeServer(tb, indexPath)
	tb.Cleanup(fs.Stop)

	logger := util.NewTestLoggerLevel(zapcore.FatalLevel)
	indexer := storage.NewIndexer(logger, internalStorage.ClientNoAuth(fs), storage.FakeIndexerOptions)
	tb.Cleanup(func() { _ = indexer.Close(context.Background()) })
	require.NoError(tb, indexer.Init(tb.Context()))

	all, err := indexer.Get(tb.Context(), &packages.GetOptions{})
	require.NoError(tb, err)
	return indexer, len(all)
}

// TestResponseOutputBenchmarkLoadsSearchIndexEnv checks that the setup of
// BenchmarkResponseOutput loads the search index named by EPR_BENCHMARK_INDEX,
// so a run against a production snapshot can't silently measure the default
// fixture instead.
func TestResponseOutputBenchmarkLoadsSearchIndexEnv(t *testing.T) {
	const indexPath = "storage/testdata/search-index-all-small.json"
	t.Setenv(benchtest.SearchIndexEnv, indexPath)
	expected := benchtest.CountIndexPackages(t, indexPath)
	require.NotEqual(t, benchtest.CountIndexPackages(t, defaultBenchmarkSearchIndexPath), expected,
		"the index used here must differ from the default one")

	_, loaded := newResponseBenchmarkIndexer(t)

	assert.Equal(t, expected, loaded)
}

// TestResponseOutputBenchmarkCases checks every case of BenchmarkResponseOutput
// on the default fixture: its query must match packages (otherwise the case
// would measure an empty response), and its output must be valid JSON that is
// the same on every run (each run must start from the same input).
func TestResponseOutputBenchmarkCases(t *testing.T) {
	t.Setenv(benchtest.SearchIndexEnv, "")
	indexer, _ := newResponseBenchmarkIndexer(t)

	require.NotEmpty(t, responseOutputCases)
	for _, c := range responseOutputCases {
		t.Run(c.name, func(t *testing.T) {
			output := c.prepare(t, indexer)

			first, err := output(t.Context())
			require.NoError(t, err)
			second, err := output(t.Context())
			require.NoError(t, err)

			assert.True(t, json.Valid(first), "output must be valid JSON")
			assert.NotEqual(t, "[]", string(first), "output must not be empty")
			assert.Equal(t, string(first), string(second), "output must be the same on every run")
		})
	}
}

// searchOutput prepares the input of /search?<query> like searchHandler.
// getSearchOutput sorts its input in place, so every run gets a copy of the
// list returned by indexer.Get, in its original order, as a new request would.
// The copy is shallow (pointers only) and timed: indexer.Get also allocates a
// new list for every request.
func searchOutput(query string) func(testing.TB, Indexer) responseOutput {
	return func(tb testing.TB, indexer Indexer) responseOutput {
		tb.Helper()
		values, err := url.ParseQuery(query)
		require.NoError(tb, err)
		// Unknown parameters are rejected to catch typos in the cases.
		filter, err := newSearchFilterFromQuery(values, false)
		require.NoError(tb, err)
		pkgs, err := indexer.Get(tb.Context(), &packages.GetOptions{Filter: filter})
		require.NoError(tb, err)
		require.NotEmpty(tb, pkgs, "no packages match /search?%s", query)

		return func(ctx context.Context) ([]byte, error) {
			return getSearchOutput(ctx, slices.Clone(pkgs))
		}
	}
}

// categoriesOutput prepares the input of /categories?<query> like
// categoriesHandler. Every run includes getCategories, which builds new
// categories from the packages: getCategoriesOutput modifies them.
func categoriesOutput(query string) func(testing.TB, Indexer) responseOutput {
	return func(tb testing.TB, indexer Indexer) responseOutput {
		tb.Helper()
		values, err := url.ParseQuery(query)
		require.NoError(tb, err)
		// Unknown parameters are rejected to catch typos in the cases.
		filter, err := newCategoriesFilterFromQuery(values, false)
		require.NoError(tb, err)
		includePolicyTemplates := false
		if v := values.Get("include_policy_templates"); v != "" {
			includePolicyTemplates, err = strconv.ParseBool(v)
			require.NoError(tb, err)
		}
		pkgs, err := indexer.Get(tb.Context(), &packages.GetOptions{Filter: filter})
		require.NoError(tb, err)
		require.NotEmpty(tb, pkgs, "no packages match /categories?%s", query)

		return func(ctx context.Context) ([]byte, error) {
			return getCategoriesOutput(ctx, getCategories(ctx, pkgs, includePolicyTemplates))
		}
	}
}

// packageIndexOutput prepares the input of /package/<name>/<version>/ like
// packageIndexHandler, for the latest version of the package in the index.
func packageIndexOutput(name string) func(testing.TB, Indexer) responseOutput {
	return func(tb testing.TB, indexer Indexer) responseOutput {
		tb.Helper()
		latest, err := indexer.Get(tb.Context(), &packages.GetOptions{Filter: &packages.Filter{
			PackageName:  name,
			Prerelease:   true,
			Experimental: true,
		}})
		require.NoError(tb, err)
		require.Len(tb, latest, 1, "latest version of package %q", name)

		opts := packages.NameVersionFilter(name, latest[0].Version)
		opts.FullData = true
		pkgs, err := indexer.Get(tb.Context(), &opts)
		require.NoError(tb, err)
		require.NotEmpty(tb, pkgs, "package %s-%s", name, latest[0].Version)
		pkg := pkgs[0]

		return func(ctx context.Context) ([]byte, error) {
			return getPackageOutput(ctx, pkg)
		}
	}
}
