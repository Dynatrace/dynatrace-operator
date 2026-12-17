// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package defaulting

import (
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/activegate"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/system"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
)

func TestDefault(t *testing.T) {
	const uid = types.UID("abc-123")

	kubeSystem := &corev1.Namespace{Name: system.Namespace, UID: uid}
	routingAG := activegate.Spec{Capabilities: []activegate.CapabilityDisplayName{activegate.RoutingCapability.DisplayName}}

	t.Run("does nothing if network zone is set", func(t *testing.T) {
		d := &dkDefaulter{apiReader: fake.NewClient()}
		dk := &dynakube.DynaKube{Spec: dynakube.DynaKubeSpec{NetworkZone: "zone", ActiveGate: routingAG}}

		require.NoError(t, d.Default(t.Context(), dk))
		assert.Equal(t, "zone", dk.Spec.NetworkZone)
		assert.Nil(t, dk.Spec.OperatorManagedNetworkZone)
	})

	t.Run("does nothing without routing ActiveGate", func(t *testing.T) {
		d := &dkDefaulter{apiReader: fake.NewClient()}
		dk := &dynakube.DynaKube{}

		require.NoError(t, d.Default(t.Context(), dk))
		assert.Empty(t, dk.Spec.NetworkZone)
		assert.Nil(t, dk.Spec.OperatorManagedNetworkZone)
	})

	t.Run("defaults operator managed network zone with routing ActiveGate", func(t *testing.T) {
		d := &dkDefaulter{apiReader: fake.NewClient(kubeSystem)}
		dk := &dynakube.DynaKube{Spec: dynakube.DynaKubeSpec{ActiveGate: routingAG}}

		require.NoError(t, d.Default(t.Context(), dk))
		assert.Empty(t, dk.Spec.NetworkZone)
		require.NotNil(t, dk.Spec.OperatorManagedNetworkZone)
		assert.Equal(t, "k8s-abc-123", dk.Spec.OperatorManagedNetworkZone.ID)
		assert.Equal(t, dynakube.NZFallbackModeDefault, dk.Spec.OperatorManagedNetworkZone.FallbackMode)
	})

	t.Run("completes partial section without routing ActiveGate, keeping user values", func(t *testing.T) {
		d := &dkDefaulter{apiReader: fake.NewClient(kubeSystem)}
		dk := &dynakube.DynaKube{Spec: dynakube.DynaKubeSpec{
			OperatorManagedNetworkZone: &dynakube.OperatorManagedNetworkZone{FallbackMode: dynakube.NZFallbackModeAny},
		}}

		require.NoError(t, d.Default(t.Context(), dk))
		assert.Equal(t, "k8s-abc-123", dk.Spec.OperatorManagedNetworkZone.ID)
		assert.Equal(t, dynakube.NZFallbackModeAny, dk.Spec.OperatorManagedNetworkZone.FallbackMode)
	})

	t.Run("defaults only fallback mode if id is set, without needing the cluster uid", func(t *testing.T) {
		d := &dkDefaulter{apiReader: fake.NewClient()}
		dk := &dynakube.DynaKube{Spec: dynakube.DynaKubeSpec{
			OperatorManagedNetworkZone: &dynakube.OperatorManagedNetworkZone{ID: "my-zone"},
		}}

		require.NoError(t, d.Default(t.Context(), dk))
		assert.Equal(t, "my-zone", dk.Spec.OperatorManagedNetworkZone.ID)
		assert.Equal(t, dynakube.NZFallbackModeDefault, dk.Spec.OperatorManagedNetworkZone.FallbackMode)
	})

	t.Run("fails if cluster uid can't be determined", func(t *testing.T) {
		d := &dkDefaulter{apiReader: fake.NewClient()}

		require.Error(t, d.Default(t.Context(), &dynakube.DynaKube{Spec: dynakube.DynaKubeSpec{ActiveGate: routingAG}}))
	})
}
