// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package main

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elastic/package-registry/packages"
)

func TestLatestPackagesVersion(t *testing.T) {
	newPackage := func(name string, version string) *packages.Package {
		p := new(packages.Package)
		p.Name = name
		p.Version = version
		return p
	}
	// newLoadedPackage decodes the package from JSON, as the storage
	// indexers load them, so its version is also parsed.
	newLoadedPackage := func(name string, version string) *packages.Package {
		var p packages.Package
		err := json.Unmarshal(fmt.Appendf(nil, `{"name": %q, "version": %q}`, name, version), &p)
		require.NoError(t, err)
		return &p
	}

	cases := []struct {
		title    string
		source   packages.Packages
		expected packages.Packages
	}{
		{
			title: "single package",
			source: packages.Packages{
				newPackage("foo", "1.2.3"),
			},
			expected: packages.Packages{
				newPackage("foo", "1.2.3"),
			},
		},
		{
			title: "single package sorted versions",
			source: packages.Packages{
				newPackage("foo", "1.2.3"),
				newPackage("foo", "1.2.2"),
				newPackage("foo", "1.2.1"),
			},
			expected: packages.Packages{
				newPackage("foo", "1.2.3"),
			},
		},
		{
			title: "single package unsorted versions",
			source: packages.Packages{
				newPackage("foo", "1.2.2"),
				newPackage("foo", "1.2.1"),
				newPackage("foo", "1.2.3"),
			},
			expected: packages.Packages{
				newPackage("foo", "1.2.3"),
			},
		},
		{
			title: "multiple packages with multiple versions",
			source: packages.Packages{
				newPackage("foo", "1.2.2"),
				newPackage("bar", "1.2.1"),
				newPackage("bar", "1.2.2"),
				newPackage("foo", "1.2.1"),
				newPackage("bar", "1.2.3"),
				newPackage("foo", "1.2.3"),
			},
			expected: packages.Packages{
				newPackage("bar", "1.2.3"),
				newPackage("foo", "1.2.3"),
			},
		},
		{
			title: "newest version by semver, not by string",
			source: packages.Packages{
				newPackage("foo", "1.9.0"),
				newPackage("foo", "1.10.0"),
			},
			expected: packages.Packages{
				newPackage("foo", "1.10.0"),
			},
		},
		{
			title: "release newer than its pre-releases",
			source: packages.Packages{
				newPackage("foo", "1.0.0-beta1"),
				newPackage("foo", "1.0.0"),
				newPackage("foo", "1.0.0-rc1"),
			},
			expected: packages.Packages{
				newPackage("foo", "1.0.0"),
			},
		},
		{
			title: "loaded packages with multiple versions",
			source: packages.Packages{
				newLoadedPackage("foo", "1.9.0"),
				newLoadedPackage("bar", "2.0.0-rc1"),
				newLoadedPackage("foo", "1.0.0-rc1"),
				newLoadedPackage("foo", "1.10.0"),
				newLoadedPackage("bar", "2.0.0"),
				newLoadedPackage("foo", "1.10.0-beta1"),
				newLoadedPackage("bar", "1.10.0"),
				newLoadedPackage("foo", "1.0.0"),
				newLoadedPackage("bar", "2.0.0-beta1"),
			},
			expected: packages.Packages{
				newLoadedPackage("bar", "2.0.0"),
				newLoadedPackage("foo", "1.10.0"),
			},
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			result := latestPackagesVersion(c.source)
			assert.EqualValues(t, c.expected, result)
		})
	}

}
