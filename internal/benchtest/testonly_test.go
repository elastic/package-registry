// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License 2.0;
// you may not use this file except in compliance with the Elastic License 2.0.

package benchtest

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNotInProductionBinary guards the rule that this package is imported only
// from test files: Go doesn't enforce it, and importing it from production code
// would link the testing package into the registry binary.
func TestNotInProductionBinary(t *testing.T) {
	const (
		registry  = "github.com/elastic/package-registry"
		benchtest = registry + "/internal/benchtest"
	)

	out, err := exec.Command("go", "list", "-deps", registry).CombinedOutput()
	require.NoError(t, err, string(out))

	deps := strings.Fields(string(out))
	// slices.Contains instead of assert.(Not)Contains, which would print the
	// whole dependency list on failure.
	assert.True(t, slices.Contains(deps, registry+"/internal/storage"), "sanity check: the dependency list of %s looks incomplete", registry)
	assert.False(t, slices.Contains(deps, benchtest), "%s is a dependency of %s: it must only be imported from _test.go files", benchtest, registry)
}
