// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetControllerAddFuncs(t *testing.T) {
	t.Run("without OLM", func(t *testing.T) {
		funcs := getControllerAddFuncs(false)

		assert.Len(t, funcs, 6) // dk, ec, pm, tls, nodes, certs
	})

	t.Run("with OLM", func(t *testing.T) {
		funcs := getControllerAddFuncs(true)

		assert.Len(t, funcs, 5) // dk, ec, pm, tls, nodes
	})

	t.Run("without HostAvailabilityDetectionEnvVar", func(t *testing.T) {
		t.Setenv(consts.HostAvailabilityDetectionEnvVar, "false")
		funcs := getControllerAddFuncs(true)

		assert.Len(t, funcs, 4) // dk, ec, pm, tls
	})
}

// The operator must only ever reconcile CRs in its own namespace.
// Namespace admins and editors elsewhere must not be able to trigger reconciliation with the operator's privileges.
// See https://access.redhat.com/kb/7151301
func TestCreateOptionsRestrictsCacheToOperatorNamespace(t *testing.T) {
	options := createOptions("dynatrace")

	require.Len(t, options.Cache.DefaultNamespaces, 1)
	assert.Contains(t, options.Cache.DefaultNamespaces, "dynatrace")
}
