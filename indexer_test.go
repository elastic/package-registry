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
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			result := latestPackagesVersion(c.source)
			assert.EqualValues(t, c.expected, result)
		})
	}

	t.Run("loaded packages", func(t *testing.T) {
		var source packages.Packages
		for _, v := range []string{"1.9.0", "1.0.0-rc1", "1.10.0", "1.10.0-beta1", "1.0.0"} {
			var p packages.Package
			err := json.Unmarshal(fmt.Appendf(nil, `{"name": "foo", "version": %q}`, v), &p)
			require.NoError(t, err)
			source = append(source, &p)
		}

		result := latestPackagesVersion(source)
		require.Len(t, result, 1)
		assert.Equal(t, "1.10.0", result[0].Version)
	})
}
