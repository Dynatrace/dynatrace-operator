// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package validation_test

import (
	"testing"

	"github.com/Dynatrace/dynatrace-operator/test/integrationtests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// TestSelfMonitoringVolumeTypes checks against the real CRD that volume types outside of the
// Pod Security Admission "restricted" profile, like hostPath, can't end up in the self-monitoring pod.
func TestSelfMonitoringVolumeTypes(t *testing.T) {
	clt := integrationtests.SetupTestEnvironment(t)

	tests := []struct {
		name    string
		volume  map[string]any
		options []client.CreateOption
		wantErr string
	}{
		{
			name:    "host-path-only",
			volume:  map[string]any{"name": "custom", "hostPath": map[string]any{"path": "/etc"}},
			wantErr: "spec.selfMonitoring.volumes[0]",
		},
		{
			name:    "host-path-strict",
			volume:  map[string]any{"name": "custom", "emptyDir": map[string]any{}, "hostPath": map[string]any{"path": "/etc"}},
			options: []client.CreateOption{client.FieldValidation("Strict")},
			wantErr: "hostPath",
		},
		{
			// Depending on the client, unknown fields are dropped instead of rejected: without a field validation setting
			// (e.g. controller-runtime client, Helm) the API server prunes the field and only warns, while strict clients like kubectl get an error.
			name:   "host-path-pruned",
			volume: map[string]any{"name": "custom", "emptyDir": map[string]any{}, "hostPath": map[string]any{"path": "/etc"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dk := selfMonitoringDynaKube(tt.name, tt.volume)

			err := clt.Create(t.Context(), dk, tt.options...)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)

			stored := &unstructured.Unstructured{}
			stored.SetGroupVersionKind(latestGVK)
			require.NoError(t, clt.Get(t.Context(), client.ObjectKeyFromObject(dk), stored))

			storedVolumes, found, err := unstructured.NestedSlice(stored.Object, "spec", "selfMonitoring", "volumes")
			require.NoError(t, err)
			require.True(t, found)
			require.Len(t, storedVolumes, 1)

			volume, ok := storedVolumes[0].(map[string]any)
			require.True(t, ok)
			assert.NotContains(t, volume, "hostPath")
			assert.Contains(t, volume, "emptyDir")
		})
	}
}

func selfMonitoringDynaKube(name string, volume map[string]any) *unstructured.Unstructured {
	dk := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{
			"apiUrl": "https://selfmonitoring.dev.dynatracelabs.com/api",
			"selfMonitoring": map[string]any{
				"volumes": []any{volume},
			},
		},
	}}
	dk.SetGroupVersionKind(latestGVK)
	dk.SetName(name)
	dk.SetNamespace(metav1.NamespaceDefault)

	return dk
}
