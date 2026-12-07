// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

//go:build e2e

package upgrade

import (
	"context"
	"testing"

	dynakubelatest "github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	dynakubev1beta5 "github.com/Dynatrace/dynatrace-operator/pkg/api/v1beta5/dynakube"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/components/activegate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/e2e-framework/pkg/envconf"
	"sigs.k8s.io/e2e-framework/pkg/features"
)

const (
	// not the k8s default (30), so the statefulset check proves the value was propagated
	agEphemeralGracePeriod = int64(45)
	agTmpVolumeName        = "ag-tmp-gateway"
)

// The checks below cover ICP-12339 (customer case ICP-12322): an ActiveGate configured via a v1beta5 DynaKube with
// useEphemeralVolume and terminationGracePeriodSeconds must keep both settings (and therefore stay without PVCs)
// after the operator is upgraded and the DynaKubes are migrated to the newer storage version.
//
// Telemetry ingest has to be enabled: the default ag-tmp-gateway PVC is only added when telemetry ingest is enabled
// and useEphemeralVolume is false. Without it, the statefulset/PVC assertions would pass even with the bug.

// setActiveGateEphemeralVolume sets the fields directly on the v1beta5 object (like the customer's kubectl-applied
// manifest), so the test does not depend on the conversion code under test.
func setActiveGateEphemeralVolume(dk *dynakubev1beta5.DynaKube) {
	dk.Spec.ActiveGate.UseEphemeralVolume = new(true)
	dk.Spec.ActiveGate.TerminationGracePeriodSeconds = new(agEphemeralGracePeriod)
}

func assessLatestDynakubeSettings(dk *dynakubelatest.DynaKube) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		var current dynakubelatest.DynaKube
		require.NoError(t, envConfig.Client().Resources().Get(ctx, dk.Name, dk.Namespace, &current))

		require.NotNil(t, current.Spec.ActiveGate.UseEphemeralVolume, "spec.activeGate.useEphemeralVolume was dropped")
		assert.True(t, *current.Spec.ActiveGate.UseEphemeralVolume)
		require.NotNil(t, current.Spec.ActiveGate.TerminationGracePeriodSeconds, "spec.activeGate.terminationGracePeriodSeconds was dropped")
		assert.Equal(t, agEphemeralGracePeriod, *current.Spec.ActiveGate.TerminationGracePeriodSeconds)

		return ctx
	}
}

func assessPreviousDynakubeSettings(dk *dynakubelatest.DynaKube) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		var current dynakubev1beta5.DynaKube
		require.NoError(t, envConfig.Client().Resources().Get(ctx, dk.Name, dk.Namespace, &current))

		require.NotNil(t, current.Spec.ActiveGate.UseEphemeralVolume, "spec.activeGate.useEphemeralVolume was dropped")
		assert.True(t, *current.Spec.ActiveGate.UseEphemeralVolume)
		require.NotNil(t, current.Spec.ActiveGate.TerminationGracePeriodSeconds, "spec.activeGate.terminationGracePeriodSeconds was dropped")
		assert.Equal(t, agEphemeralGracePeriod, *current.Spec.ActiveGate.TerminationGracePeriodSeconds)

		return ctx
	}
}

func assessActiveGateEphemeral(dk *dynakubelatest.DynaKube) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		resources := envConfig.Client().Resources()
		stsName := activegate.GetActiveGateStateFulSetName(dk)

		var sts appsv1.StatefulSet
		require.NoError(t, resources.Get(ctx, stsName, dk.Namespace, &sts))

		assert.Empty(t, sts.Spec.VolumeClaimTemplates, "activegate statefulset must not have volumeClaimTemplates")

		foundTmpVolume := false

		for _, volume := range sts.Spec.Template.Spec.Volumes {
			if volume.Name == agTmpVolumeName {
				foundTmpVolume = true

				assert.NotNil(t, volume.EmptyDir, "%s must be an emptyDir", agTmpVolumeName)
			}
		}

		assert.True(t, foundTmpVolume, "volume %s not found in activegate statefulset", agTmpVolumeName)

		require.NotNil(t, sts.Spec.Template.Spec.TerminationGracePeriodSeconds)
		assert.Equal(t, agEphemeralGracePeriod, *sts.Spec.Template.Spec.TerminationGracePeriodSeconds)

		var pvcs corev1.PersistentVolumeClaimList
		require.NoError(t, resources.WithNamespace(dk.Namespace).List(ctx, &pvcs))

		for _, pvc := range pvcs.Items {
			assert.NotContains(t, pvc.Name, stsName, "unexpected activegate PVC %s", pvc.Name)
		}

		return ctx
	}
}
