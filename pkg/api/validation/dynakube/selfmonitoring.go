// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"context"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/validation/volumes"
)

const warningSelfMonitoringDisabled = "We recommend enabling self-monitoring in the DynaKube to detect and resolve issues, and to accelerate any support investigation that may be needed."

func selfMonitoringDisabled(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	if !dk.IsSelfMonitoringEnabled() {
		return warningSelfMonitoringDisabled
	}

	return ""
}

func conflictingSelfMonitoringVolumes(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	if !dk.IsSelfMonitoringEnabled() {
		return ""
	}

	return volumes.Conflicts(volumes.Reserved{
		Subject:      "The DynaKube's selfMonitoring specification",
		Volumes:      dk.Spec.SelfMonitoring.Volumes,
		VolumeMounts: dk.Spec.SelfMonitoring.VolumeMounts,
		Names:        prometheusmonitoring.SelfMonitoringVolumeNames,
		MountPaths:   prometheusmonitoring.SelfMonitoringVolumeMountPaths,
	})
}
