// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package defaulting

import (
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestPMDefault(t *testing.T) {
	t.Run("defaults resources of all components", func(t *testing.T) {
		pm := &prometheusmonitoring.PrometheusMonitoring{}

		require.NoError(t, (&pmDefaulter{}).Default(t.Context(), pm))

		assert.Equal(t, newResources("1", "6Gi", "6Gi"), pm.Spec.Scraper.Resources)
		assert.Equal(t, newResources("2", "8Gi", "8Gi"), pm.Spec.Gateway.Resources)
		assert.Equal(t, newResources("10m", "150Mi", "200Mi"), pm.Spec.TargetAllocator.Resources)
	})

	t.Run("keeps user configured resources", func(t *testing.T) {
		custom := corev1.ResourceRequirements{
			Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("1Gi")},
		}
		pm := &prometheusmonitoring.PrometheusMonitoring{}
		pm.Spec.Scraper.Resources = custom

		require.NoError(t, (&pmDefaulter{}).Default(t.Context(), pm))

		assert.Equal(t, custom, pm.Spec.Scraper.Resources)
		assert.Equal(t, newResources("2", "8Gi", "8Gi"), pm.Spec.Gateway.Resources)
	})

	t.Run("defaults are not shared between objects", func(t *testing.T) {
		pm := &prometheusmonitoring.PrometheusMonitoring{}
		require.NoError(t, (&pmDefaulter{}).Default(t.Context(), pm))

		pm.Spec.Scraper.Resources.Requests[corev1.ResourceCPU] = resource.MustParse("9")

		assert.Equal(t, newResources("1", "6Gi", "6Gi"), scraperResources)
	})
}
