// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/types"
	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"
)

func TestVolumeConflicts(t *testing.T) {
	base := ReservedVolumes{
		Subject:    "The subject",
		Names:      []string{"reserved"},
		MountPaths: []string{"/reserved"},
	}

	nested := base
	nested.MountPaths = []string{"/reserved/nested"}

	tests := []struct {
		name         string
		reserved     *ReservedVolumes
		volumes      types.Volumes
		mounts       []corev1.VolumeMount
		wantContains []string
	}{
		{name: "nothing configured"},
		{
			name:    "volume without mount",
			volumes: types.Volumes{testVolume("custom")},
		},
		{
			name:    "non conflicting volume and mount",
			volumes: types.Volumes{testVolume("custom")},
			mounts:  []corev1.VolumeMount{{Name: "custom", MountPath: "/custom"}},
		},
		{
			name:    "path sharing only a name prefix with a reserved path",
			volumes: types.Volumes{testVolume("custom")},
			mounts:  []corev1.VolumeMount{{Name: "custom", MountPath: "/reserved-other"}},
		},
		{
			name:         "reserved volume name",
			volumes:      types.Volumes{testVolume("custom"), testVolume("reserved")},
			wantContains: []string{"The subject", "volume name", "reserved"},
		},
		{
			name:         "mount without matching volume",
			mounts:       []corev1.VolumeMount{{Name: "missing", MountPath: "/custom"}},
			wantContains: []string{"The subject", "not defined", "missing"},
		},
		{
			name:         "mount on reserved path",
			volumes:      types.Volumes{testVolume("custom")},
			mounts:       []corev1.VolumeMount{{Name: "custom", MountPath: "/reserved"}},
			wantContains: []string{"The subject", "volume mount path", "/reserved"},
		},
		{
			name:         "mount nested in reserved path",
			volumes:      types.Volumes{testVolume("custom")},
			mounts:       []corev1.VolumeMount{{Name: "custom", MountPath: "/reserved/nested"}},
			wantContains: []string{"volume mount path", "/reserved/nested"},
		},
		{
			name:         "mount on parent of reserved path",
			volumes:      types.Volumes{testVolume("custom")},
			mounts:       []corev1.VolumeMount{{Name: "custom", MountPath: "/"}},
			wantContains: []string{"volume mount path"},
		},
		{
			name:         "mount on grandparent of nested reserved path",
			reserved:     &nested,
			volumes:      types.Volumes{testVolume("custom")},
			mounts:       []corev1.VolumeMount{{Name: "custom", MountPath: "/"}},
			wantContains: []string{"volume mount path", "/"},
		},
		{
			name:         "mount on parent of nested reserved path",
			reserved:     &nested,
			volumes:      types.Volumes{testVolume("custom")},
			mounts:       []corev1.VolumeMount{{Name: "custom", MountPath: "/reserved"}},
			wantContains: []string{"volume mount path", "/reserved"},
		},
		{
			name:     "sibling of nested reserved path",
			reserved: &nested,
			volumes:  types.Volumes{testVolume("custom")},
			mounts:   []corev1.VolumeMount{{Name: "custom", MountPath: "/reserved/other"}},
		},
		{
			name:         "mount path escaping into reserved path",
			volumes:      types.Volumes{testVolume("custom")},
			mounts:       []corev1.VolumeMount{{Name: "custom", MountPath: "/custom/../reserved"}},
			wantContains: []string{"volume mount path", "/custom/../reserved"},
		},
		{
			name:         "relative mount path against absolute reserved path",
			volumes:      types.Volumes{testVolume("custom")},
			mounts:       []corev1.VolumeMount{{Name: "custom", MountPath: "relative"}},
			wantContains: []string{"invalid volume mount path", "relative"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := base
			if tt.reserved != nil {
				r = *tt.reserved
			}

			r.Volumes = tt.volumes
			r.VolumeMounts = tt.mounts

			msg := VolumeConflicts(r)

			if len(tt.wantContains) == 0 {
				assert.Empty(t, msg)

				return
			}

			for _, want := range tt.wantContains {
				assert.Contains(t, msg, want)
			}
		})
	}

	t.Run("reports the name conflict before the mount conflict", func(t *testing.T) {
		r := base
		r.Volumes = types.Volumes{testVolume("reserved")}
		r.VolumeMounts = []corev1.VolumeMount{{Name: "missing", MountPath: "/reserved"}}

		assert.Contains(t, VolumeConflicts(r), "volume name")
	})

	t.Run("no reserved values", func(t *testing.T) {
		r := ReservedVolumes{
			Volumes:      types.Volumes{testVolume("anything")},
			VolumeMounts: []corev1.VolumeMount{{Name: "anything", MountPath: "/anything"}},
		}

		assert.Empty(t, VolumeConflicts(r))
	})
}

func testVolume(name string) types.Volume {
	return types.Volume{Name: name, AllowedVolumeSource: types.AllowedVolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}
}
