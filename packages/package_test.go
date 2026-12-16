// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package packages

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

var (
	title = "foo"
)

func TestValidate(t *testing.T) {
	var packageTests = []struct {
		p           Package
		valid       bool
		description string
	}{
		{
			Package{},
			false,
			"empty",
		},
		{
			Package{
				BasePackage: BasePackage{
					Title: &title,
				},
			},
			false,
			"missing description",
		},
		{
			Package{
				BasePackage: BasePackage{
					Title: &title,
					Conditions: &Conditions{
						Kibana: &KibanaConditions{Version: "bar"},
					},
				},
			},
			false,
			"invalid Kibana version",
		},
		{
			Package{
				BasePackage: BasePackage{
					Title:       &title,
					Description: "my description",
					Conditions: &Conditions{
						Kibana: &KibanaConditions{Version: ">=1.2.3 <=4.5.6"},
					},
					Categories: []string{"custom", "foo"},
					Version:    "1.2.3",
				},
				FormatVersion: "1.0.0",
			},
			true,
			"unknown category",
		},
		{
			Package{
				BasePackage: BasePackage{
					Title:       &title,
					Description: "my description",
					Categories:  []string{"custom", "web"},
				},
			},
			false,
			"missing format_version",
		},
		{
			Package{
				BasePackage: BasePackage{
					Title:       &title,
					Description: "my description",
					Categories:  []string{"custom", "web"},
				},
				FormatVersion: "1.0",
			},
			false,
			"invalid format_version",
		},
		{
			Package{
				BasePackage: BasePackage{
					Title:       &title,
					Description: "my description",
					Version:     "1.0",
					Categories:  []string{"custom", "web"},
				},
				FormatVersion: "1.0.0",
			},
			false,
			"invalid package version",
		},
		{
			Package{
				BasePackage: BasePackage{
					Title:       &title,
					Description: "my description",
					Version:     "1.2.3",
					Categories:  []string{"custom", "web"},
				},
				FormatVersion: "1.0.0",
			},
			true,
			"complete",
		},
	}
	for _, tt := range packageTests {
		t.Run(tt.description, func(t *testing.T) {
			err := tt.p.Validate()

			if tt.valid {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

var kibanaVersionPackageTests = []struct {
	description   string
	constraint    string
	kibanaVersion string
	check         bool
}{
	{
		"last major",
		">= 7.0.0",
		"6.7.0",
		false,
	},
	{
		"next minor",
		">= 7.0.0",
		"7.1.0",
		true,
	},
	{
		"next minor tilde",
		"~7",
		"7.1.0",
		true,
	},
	{
		"next minor tilde, x",
		"~7.x.x",
		"7.1.0",
		true,
	},
	{
		"next minor tilde, not matching",
		"~7.0.0",
		"7.1.0",
		false,
	},
	{
		"next minor tilde, matching",
		"~7.0.x",
		"7.0.2",
		true,
	},
	{
		"inside major, not",
		"^7.6.0",
		"7.0.2",
		false,
	},
	{
		"inside major",
		"^7.6.0",
		"7.12.2",
		true,
	},
}

func TestHasKibanaVersion(t *testing.T) {
	for _, tt := range kibanaVersionPackageTests {
		t.Run(tt.description, func(t *testing.T) {

			constraint, err := semver.NewConstraint(tt.constraint)
			assert.NoError(t, err)

			p := Package{
				BasePackage: BasePackage{
					Conditions: &Conditions{
						Kibana: &KibanaConditions{
							constraint: constraint,
						},
					},
				},
			}

			kibanaVersion, err := semver.NewVersion(tt.kibanaVersion)
			assert.NoError(t, err)

			check := p.HasKibanaVersion(kibanaVersion)
			assert.Equal(t, tt.check, check)

		})
	}
}

func TestValidateInputPackageReference(t *testing.T) {

	fsBuilder := func(p *Package) (PackageFileSystem, error) {
		return NewExtractedPackageFileSystem(p)
	}
	cases := []struct {
		title         string
		packagePath   string
		expectedError bool
	}{
		{
			// data stream has only `package`
			title:         "valid package reference stream",
			packagePath:   "../testdata/package/package_reference_stream/0.1.0",
			expectedError: false,
		},
		{
			// package has not `input` or `package`
			title:         "invalid package",
			packagePath:   "./testdata/input_validation/stream_validation_invalid/0.1.0",
			expectedError: true,
		},
		{
			// input has `package` only
			title:         "input with package only is valid",
			packagePath:   "../testdata/package/package_reference/0.1.0",
			expectedError: false,
		},
		{
			// input has `type` only
			title:         "input with type only is valid",
			packagePath:   "./testdata/input_validation/policy_template_type_input/0.1.0",
			expectedError: false,
		},
		{
			// input has both `type` and `package`
			title:         "input with both type and package is invalid",
			packagePath:   "./testdata/input_validation/policy_template_both_inputs/0.1.0",
			expectedError: true,
		},
	}

	logger := zap.Must(zap.NewDevelopment())
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			_, err := NewPackage(logger, c.packagePath, fsBuilder)
			if c.expectedError {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestNewPackageFromPath(t *testing.T) {
	packagePath := "../testdata/package/reference/1.0.0"
	absPath, err := filepath.Abs(packagePath)
	require.NoError(t, err)

	cases := []struct {
		title string
		path  string
	}{
		{
			title: "relative path",
			path:  packagePath,
		},
		{
			title: "relative path with slash",
			path:  packagePath + "/",
		},
		{
			title: "absolute path",
			path:  absPath,
		},
		{
			title: "absolute path with slash",
			path:  absPath + "/",
		},
	}

	fsBuilder := func(p *Package) (PackageFileSystem, error) {
		return NewExtractedPackageFileSystem(p)
	}

	logger := zap.Must(zap.NewDevelopment())
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			_, err := NewPackage(logger, c.path, fsBuilder)
			assert.NoError(t, err)
		})
	}
}

func TestNewPackageGroupMetadata(t *testing.T) {
	const manifest = `format_version: 3.6.0
name: group_member
title: Group member
description: Package for group metadata tests.
version: 1.0.0
type: integration
group: nginx
metadata:
  group:
    title: From manifest
`
	const groupIcon = `<svg xmlns="http://www.w3.org/2000/svg"/>`

	cases := []struct {
		title            string
		files            map[string]string
		expectedMetadata *Metadata
		expectedError    string
	}{
		{
			title: "group.yml",
			files: map[string]string{
				"group.yml": `title: Nginx
description: Collect logs and metrics from Nginx servers.
icons:
  - src: /img/logo_group.svg
    title: Nginx logo
    size: 32x32
    type: image/svg+xml
`,
				"img/logo_group.svg": groupIcon,
			},
			expectedMetadata: &Metadata{
				Group: &GroupMetadata{
					Title:       "Nginx",
					Description: "Collect logs and metrics from Nginx servers.",
					Icons: []Image{{
						Src:   "/img/logo_group.svg",
						Path:  "/package/group_member/1.0.0/img/logo_group.svg",
						Title: "Nginx logo",
						Size:  "32x32",
						Type:  "image/svg+xml",
					}},
				},
			},
		},
		{
			title: "group.yml with title only",
			files: map[string]string{
				"group.yml": "title: Nginx\n",
			},
			expectedMetadata: &Metadata{Group: &GroupMetadata{Title: "Nginx"}},
		},
		{
			title:            "no group.yml",
			expectedMetadata: nil,
		},
		{
			title: "group.yml without title",
			files: map[string]string{
				"group.yml": "description: Collect logs and metrics from Nginx servers.\n",
			},
			expectedError: "invalid group.yml",
		},
		{
			title: "malformed group.yml",
			files: map[string]string{
				"group.yml": "title: [\n",
			},
			expectedError: "failed to parse group.yml",
		},
		{
			title: "group.yml with missing icon",
			files: map[string]string{
				"group.yml": "title: Nginx\nicons:\n  - src: /img/logo_group.svg\n",
			},
			expectedError: `icon "/img/logo_group.svg" not found`,
		},
	}

	fsBuilder := func(p *Package) (PackageFileSystem, error) {
		return NewExtractedPackageFileSystem(p)
	}
	logger := zap.Must(zap.NewDevelopment())
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			packagePath := filepath.Join(t.TempDir(), "group_member", "1.0.0")
			files := map[string]string{
				"manifest.yml":   manifest,
				"docs/README.md": "# Group member\n",
			}
			for name, content := range c.files {
				files[name] = content
			}
			for name, content := range files {
				filePath := filepath.Join(packagePath, filepath.FromSlash(name))
				require.NoError(t, os.MkdirAll(filepath.Dir(filePath), 0o755))
				require.NoError(t, os.WriteFile(filePath, []byte(content), 0o644))
			}

			p, err := NewPackage(logger, packagePath, fsBuilder)
			if c.expectedError != "" {
				assert.ErrorContains(t, err, c.expectedError)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, p)
			assert.Equal(t, c.expectedMetadata, p.Metadata)
		})
	}
}

func TestMustParsePackageFromPath(t *testing.T) {
	cases := []struct {
		title         string
		path          string
		zip           bool
		expectedError bool
	}{
		{
			title:         "unknown category",
			path:          "../testdata/local-storage/nodirentries-1.0.0.zip",
			zip:           true,
			expectedError: true,
		},
		{
			title:         "valid package",
			path:          "../testdata/package/reference/1.0.0",
			zip:           false,
			expectedError: false,
		},
	}

	zipFsBuilder := func(p *Package) (PackageFileSystem, error) {
		return NewZipPackageFileSystem(p)
	}
	fsBuilder := func(p *Package) (PackageFileSystem, error) {
		return NewExtractedPackageFileSystem(p)
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			builder := fsBuilder
			if c.zip {
				builder = zipFsBuilder
			}
			_, err := MustParsePackage(c.path, builder)
			if c.expectedError {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestIsPrerelease(t *testing.T) {
	cases := []struct {
		version    string
		prerelease bool
	}{
		{"0.1.0-rc1", true},
		{"0.1.0", false}, // Tech preview package should not be filtered by prerelease flag
		{"1.0.0-beta1", true},
		{"1.0.0-rc.1", true},
		{"1.0.0-SNAPSHOT", true},
		{"1.0.0", false},
	}

	for _, c := range cases {
		t.Run(c.version, func(t *testing.T) {
			semver := semver.MustParse(c.version)
			assert.Equal(t, c.prerelease, isPrerelease(semver))
		})
	}
}

func BenchmarkNewPackage(b *testing.B) {
	fsBuilder := func(p *Package) (PackageFileSystem, error) {
		return NewExtractedPackageFileSystem(p)
	}
	logger := zap.Must(zap.NewDevelopment())
	for b.Loop() {
		_, err := NewPackage(logger, "../testdata/package/reference/1.0.0", fsBuilder)
		assert.NoError(b, err)
	}
}

func BenchmarkNewZipPackage(b *testing.B) {
	fsBuilder := func(p *Package) (PackageFileSystem, error) {
		return NewZipPackageFileSystem(p)
	}
	logger := zap.Must(zap.NewDevelopment())
	for b.Loop() {
		_, err := NewPackage(logger, "../testdata/local-storage/example-1.0.1.zip", fsBuilder)
		assert.NoError(b, err)
	}
}

func TestPackageSetRuntimeFields(t *testing.T) {
	p := &Package{
		FormatVersion: "3.5.0",
		BasePackage: BasePackage{
			Version: "3.6.0",
			Conditions: &Conditions{
				Kibana: &KibanaConditions{
					Version: "^8.5.0",
				},
				Agent: &AgentConditions{
					Version: "^8.5.0",
				},
			},
		},
	}

	expectedVersion, err := semver.NewVersion("3.6.0")
	require.NoError(t, err)
	expectedKibanaConstraint, err := semver.NewConstraint("^8.5.0")
	require.NoError(t, err)
	expectedAgentConstraint, err := semver.NewConstraint("^8.5.0")
	require.NoError(t, err)

	err = p.setRuntimeFields()
	require.NoError(t, err)
	require.NotNil(t, p.versionSemVer)
	require.NotNil(t, p.Conditions.Kibana.constraint)
	require.NotNil(t, p.Conditions.Agent.constraint)
	require.NotNil(t, p.specMajorMinorSemVer)

	assert.Equal(t, expectedVersion, p.versionSemVer)
	assert.Equal(t, expectedKibanaConstraint, p.Conditions.Kibana.constraint)
	assert.Equal(t, expectedAgentConstraint, p.Conditions.Agent.constraint)
	assert.Equal(t, "3.5.0", p.specMajorMinorSemVer.String())
}

func TestHasAgentVersion(t *testing.T) {
	constraint, err := semver.NewConstraint("^5.6.0")
	require.NoError(t, err)

	tests := []struct {
		name       string
		pkg        *Package
		versionStr string
		expected   bool
	}{
		{
			name: "no agent conditions",
			pkg: &Package{
				BasePackage: BasePackage{
					Conditions: &Conditions{},
				},
			},
			versionStr: "8.5.0",
			expected:   true,
		},
		{
			name: "no conditions",
			pkg: &Package{
				BasePackage: BasePackage{},
			},
			versionStr: "8.5.0",
			expected:   true,
		},
		{
			name: "empty input version",
			pkg: &Package{
				BasePackage: BasePackage{},
			},
			versionStr: "",
			expected:   true,
		},
		{
			name: "package without runtime conditions",
			pkg: &Package{
				BasePackage: BasePackage{
					Conditions: &Conditions{
						Agent: &AgentConditions{
							Version: "^5.6.0",
						},
					},
				},
			},
			versionStr: "4.5.0",
			expected:   true,
		},
		{
			name: "package with runtime conditions, valid check",
			pkg: &Package{
				BasePackage: BasePackage{
					Conditions: &Conditions{
						Agent: &AgentConditions{
							Version:    "^5.6.0",
							constraint: constraint,
						},
					},
				},
			},
			versionStr: "5.8.0",
			expected:   true,
		},
		{
			name: "package with runtime conditions, not valid check",
			pkg: &Package{
				BasePackage: BasePackage{
					Conditions: &Conditions{
						Agent: &AgentConditions{
							Version:    "^5.6.0",
							constraint: constraint,
						},
					},
				},
			},
			versionStr: "5.5.0",
			expected:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			var version *semver.Version
			if tt.versionStr != "" {
				var err error
				version, err = semver.NewVersion(tt.versionStr)
				require.NoError(t, err)
			}

			result := tt.pkg.HasAgentVersion(version)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestHasCompatibleSpec(t *testing.T) {
	tests := []struct {
		name          string
		formatVersion string
		specMin       string
		specMax       string
		expected      bool
	}{
		{name: "no bounds", formatVersion: "3.5.2", expected: true},
		{name: "min equal to spec", formatVersion: "3.5.2", specMin: "3.5", expected: true},
		{name: "min above spec", formatVersion: "3.5.2", specMin: "3.6", expected: false},
		{name: "min below spec", formatVersion: "3.5.2", specMin: "2.10", expected: true},
		{name: "max equal to spec, patch ignored", formatVersion: "3.5.2", specMax: "3.5", expected: true},
		{name: "max below spec", formatVersion: "3.5.2", specMax: "3.4", expected: false},
		{name: "max above spec", formatVersion: "3.5.2", specMax: "3.10", expected: true},
		{name: "spec within bounds", formatVersion: "3.5.2", specMin: "3.0", specMax: "3.5", expected: true},
		{name: "spec outside bounds", formatVersion: "2.9.0", specMin: "3.0", specMax: "3.5", expected: false},
		{name: "prerelease min below spec", formatVersion: "3.5.0", specMin: "3.5-beta", expected: true},
		{name: "prerelease max below spec", formatVersion: "3.5.0", specMax: "3.5-beta", expected: false},
		{name: "prerelease spec matches min", formatVersion: "3.6.0-next", specMin: "3.6", expected: true},
		{name: "prerelease spec above max", formatVersion: "3.6.0-next", specMax: "3.5", expected: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &Package{
				FormatVersion: tt.formatVersion,
				BasePackage:   BasePackage{Version: "1.0.0"},
			}
			require.NoError(t, p.setRuntimeFields())

			var specMin, specMax *semver.Version
			if tt.specMin != "" {
				specMin = semver.MustParse(tt.specMin)
			}
			if tt.specMax != "" {
				specMax = semver.MustParse(tt.specMax)
			}

			compatible, err := p.HasCompatibleSpec(specMin, specMax, nil)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, compatible)
		})
	}

	t.Run("spec version not set", func(t *testing.T) {
		p := &Package{}
		_, err := p.HasCompatibleSpec(semver.MustParse("3.0"), nil, nil)
		assert.Error(t, err)
	})
}
