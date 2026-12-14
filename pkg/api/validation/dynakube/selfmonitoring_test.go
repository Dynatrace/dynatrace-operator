// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/types"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/installconfig"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

func TestSelfMonitoringDisabled(t *testing.T) {
	// The shared test helpers opt every DynaKube into self-monitoring, so the validator is called directly here.
	validator := &Validator{apiReader: fake.NewClient(), modules: installconfig.GetModules()}

	t.Run("warns when self-monitoring is not configured", func(t *testing.T) {
		dk := &dynakube.DynaKube{ObjectMeta: defaultDynakubeObjectMeta, Spec: dynakube.DynaKubeSpec{APIURL: testAPIURL}}

		warnings, err := validator.ValidateCreate(t.Context(), dk)
		require.NoError(t, err)
		assert.Equal(t, []string{warningSelfMonitoringDisabled}, []string(warnings))
	})

	t.Run("warns when self-monitoring is removed", func(t *testing.T) {
		oldDK := &dynakube.DynaKube{ObjectMeta: defaultDynakubeObjectMeta, Spec: dynakube.DynaKubeSpec{APIURL: testAPIURL, SelfMonitoring: &dynakube.SelfMonitoringSpec{}}}
		newDK := &dynakube.DynaKube{ObjectMeta: defaultDynakubeObjectMeta, Spec: dynakube.DynaKubeSpec{APIURL: testAPIURL}}

		warnings, err := validator.ValidateUpdate(t.Context(), oldDK, newDK)
		require.NoError(t, err)
		assert.Contains(t, warnings, warningSelfMonitoringDisabled)
	})

	t.Run("no warning when self-monitoring is configured", func(t *testing.T) {
		assertAllowedWithoutWarnings(t, &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec:       dynakube.DynaKubeSpec{APIURL: testAPIURL, SelfMonitoring: &dynakube.SelfMonitoringSpec{}},
		})
	})
}

func TestConflictingSelfMonitoringVolumes(t *testing.T) {
	t.Run("no self-monitoring", func(t *testing.T) {
		dk := &dynakube.DynaKube{ObjectMeta: defaultDynakubeObjectMeta, Spec: dynakube.DynaKubeSpec{APIURL: testAPIURL}}

		assert.Empty(t, conflictingSelfMonitoringVolumes(t.Context(), nil, dk))
	})

	t.Run("non conflicting custom volume", func(t *testing.T) {
		dk := newSelfMonitoringDK(dynakube.SelfMonitoringSpec{
			Volumes:      types.Volumes{{Name: "custom", AllowedVolumeSource: emptyDirSource()}},
			VolumeMounts: []corev1.VolumeMount{{Name: "custom", MountPath: "/custom"}},
		})

		assert.Empty(t, conflictingSelfMonitoringVolumes(t.Context(), nil, dk))
	})

	t.Run("conflicting volume name", func(t *testing.T) {
		for _, reserved := range prometheusmonitoring.SelfMonitoringVolumeNames {
			dk := newSelfMonitoringDK(dynakube.SelfMonitoringSpec{Volumes: types.Volumes{{Name: reserved, AllowedVolumeSource: emptyDirSource()}}})

			msg := conflictingSelfMonitoringVolumes(t.Context(), nil, dk)

			assert.Contains(t, msg, reserved)
			assert.Contains(t, msg, "volume name")
		}
	})

	t.Run("conflicting volume mount path", func(t *testing.T) {
		for _, reserved := range prometheusmonitoring.SelfMonitoringVolumeMountPaths {
			dk := newSelfMonitoringDK(dynakube.SelfMonitoringSpec{
				Volumes:      types.Volumes{{Name: "custom", AllowedVolumeSource: emptyDirSource()}},
				VolumeMounts: []corev1.VolumeMount{{Name: "custom", MountPath: reserved + "/nested"}},
			})

			msg := conflictingSelfMonitoringVolumes(t.Context(), nil, dk)

			assert.Contains(t, msg, reserved)
			assert.Contains(t, msg, "volume mount path")
		}
	})

	t.Run("volume mount without matching volume", func(t *testing.T) {
		dk := newSelfMonitoringDK(dynakube.SelfMonitoringSpec{VolumeMounts: []corev1.VolumeMount{{Name: "missing", MountPath: "/custom"}}})

		assert.Contains(t, conflictingSelfMonitoringVolumes(t.Context(), nil, dk), "missing")
	})

	t.Run("rejected by the webhook", func(t *testing.T) {
		dk := newSelfMonitoringDK(dynakube.SelfMonitoringSpec{Volumes: types.Volumes{{Name: prometheusmonitoring.TLSVolumeName, AllowedVolumeSource: emptyDirSource()}}})

		assertDenied(t, []string{prometheusmonitoring.TLSVolumeName}, dk)
	})
}

func emptyDirSource() types.AllowedVolumeSource {
	return types.AllowedVolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}
}

func newSelfMonitoringDK(spec dynakube.SelfMonitoringSpec) *dynakube.DynaKube {
	return &dynakube.DynaKube{ObjectMeta: defaultDynakubeObjectMeta, Spec: dynakube.DynaKubeSpec{APIURL: testAPIURL, SelfMonitoring: &spec}}
}
