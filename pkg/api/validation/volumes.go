// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/types"
	corev1 "k8s.io/api/core/v1"
)

const (
	errorConflictingVolumeName      = `%s uses a volume name that conflicts with an internally managed volume: %s. Please use a different name.`
	errorInvalidVolumeMount         = `%s has a volume mount referencing a volume that is not defined in its volumes: %s.`
	errorInvalidVolumeMountPath     = `%s has an invalid volume mount path: %s.`
	errorConflictingVolumeMountPath = `%s uses a volume mount path that conflicts with an internally managed volume: %s. Please use a different path.`
)

// ReservedVolumes describes the user provided volumes of a pod and the names and mount paths the operator manages itself.
type ReservedVolumes struct {
	// Subject starts every error message, e.g. "The DynaKube's selfMonitoring specification".
	Subject string
	// Volumes and VolumeMounts are the user provided ones.
	Volumes      types.Volumes
	VolumeMounts []corev1.VolumeMount
	// Names and MountPaths are reserved by the operator.
	Names      []string
	MountPaths []string
}

// VolumeConflicts returns an error message for the first user provided volume or mount that conflicts with the reserved ones, or an empty string.
// It only checks for name and path clashes. The allowed volume types are restricted by types.AllowedVolumeSource (e.g. no hostPath),
// and enforced by the CRD schema: unsupported volume sources are either rejected or dropped by the API server, depending on the client.
func VolumeConflicts(r ReservedVolumes) string {
	if msg := conflictingNames(r); msg != "" {
		return msg
	}

	return conflictingMounts(r)
}

func conflictingNames(r ReservedVolumes) string {
	for _, volume := range r.Volumes {
		if slices.Contains(r.Names, volume.Name) {
			return fmt.Sprintf(errorConflictingVolumeName, r.Subject, volume.Name)
		}
	}

	return ""
}

func conflictingMounts(r ReservedVolumes) string {
	for _, mount := range r.VolumeMounts {
		if !slices.ContainsFunc(r.Volumes, func(volume types.Volume) bool { return volume.Name == mount.Name }) {
			return fmt.Sprintf(errorInvalidVolumeMount, r.Subject, mount.Name)
		}

		for _, reserved := range r.MountPaths {
			overlap, err := pathsOverlap(reserved, mount.MountPath)
			if err != nil {
				return fmt.Sprintf(errorInvalidVolumeMountPath, r.Subject, mount.MountPath)
			}

			if overlap {
				return fmt.Sprintf(errorConflictingVolumeMountPath, r.Subject, mount.MountPath)
			}
		}
	}

	return ""
}

func pathsOverlap(a, b string) (bool, error) {
	inside, err := isWithin(a, b)
	if err != nil || inside {
		return inside, err
	}

	return isWithin(b, a)
}

func isWithin(parent, child string) (bool, error) {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false, err
	}

	return rel != ".." && !strings.HasPrefix(rel, "../"), nil
}
