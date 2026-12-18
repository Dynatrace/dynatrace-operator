// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"context"
	"fmt"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	dtvalidation "github.com/Dynatrace/dynatrace-operator/pkg/api/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func conflictingVolumes(_ context.Context, _ client.Reader, pm *prometheusmonitoring.PrometheusMonitoring) string {
	components := []struct {
		name  string
		spec  prometheusmonitoring.PodSpec
		names []string
		paths []string
	}{
		{"targetAllocator", pm.Spec.TargetAllocator.PodSpec, prometheusmonitoring.TargetAllocatorVolumeNames, prometheusmonitoring.TargetAllocatorVolumeMountPaths},
		{"scraper", pm.Spec.Scraper.PodSpec, prometheusmonitoring.ScraperVolumeNames, prometheusmonitoring.ScraperVolumeMountPaths},
		{"gateway", pm.Spec.Gateway.PodSpec, prometheusmonitoring.GatewayVolumeNames, prometheusmonitoring.GatewayVolumeMountPaths},
	}

	for _, c := range components {
		msg := dtvalidation.VolumeConflicts(dtvalidation.ReservedVolumes{
			Subject:      fmt.Sprintf("The PrometheusMonitoring's %s specification", c.name),
			Volumes:      c.spec.Volumes,
			VolumeMounts: c.spec.VolumeMounts,
			Names:        c.names,
			MountPaths:   c.paths,
		})
		if msg != "" {
			return msg
		}
	}

	return ""
}
