// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package k8sstatefulset

import (
	"context"
	"errors"
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

const ns = "dynatrace"

func TestResolveReplicas(t *testing.T) {
	const name = "test-statefulset"

	objectKey := client.ObjectKey{Name: name, Namespace: ns}
	testErr := errors.New("kube api failure")

	tests := []struct {
		name            string
		reader          client.Reader
		defaultReplicas *int32
		expected        int32
		expectedErr     error
	}{
		{
			name:            "returns provided default replicas",
			reader:          fake.NewClient(&appsv1.StatefulSet{Name: name, Namespace: ns, Spec: appsv1.StatefulSetSpec{Replicas: new(int32(7))}}),
			defaultReplicas: new(int32(3)),
			expected:        int32(3),
		},
		{
			name:     "returns statefulset replicas when found",
			reader:   fake.NewClient(&appsv1.StatefulSet{Name: name, Namespace: ns, Spec: appsv1.StatefulSetSpec{Replicas: new(int32(5))}}),
			expected: int32(5),
		},
		{
			name:     "returns one when statefulset has nil replicas",
			reader:   fake.NewClient(&appsv1.StatefulSet{Name: name, Namespace: ns}),
			expected: int32(1),
		},
		{
			name:     "returns one when statefulset is not found",
			reader:   fake.NewClient(),
			expected: int32(1),
		},
		{
			name: "returns error on kube reader failure",
			reader: fake.NewClientWithInterceptors(interceptor.Funcs{
				Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return testErr
				},
			}),
			expectedErr: testErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			replicas, err := ResolveReplicas(t.Context(), tc.reader, objectKey, tc.defaultReplicas)

			if tc.expectedErr != nil {
				require.ErrorIs(t, err, tc.expectedErr)
				assert.Equal(t, int32(0), replicas)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.expected, replicas)
		})
	}
}

func TestResolveAndSetReplicas(t *testing.T) {
	const name = "test-statefulset"

	testErr := errors.New("kube api failure")

	tests := []struct {
		name            string
		reader          client.Reader
		defaultReplicas *int32
		expected        *int32
		expectedErr     error
	}{
		{
			name: "sets replicas from resolved statefulset",
			reader: fake.NewClient(&appsv1.StatefulSet{
				Name: name, Namespace: ns,
				Spec: appsv1.StatefulSetSpec{Replicas: new(int32(6))},
			}),
			expected: new(int32(6)),
		},
		{
			name:            "sets replicas from provided default",
			reader:          fake.NewClient(),
			defaultReplicas: new(int32(4)),
			expected:        new(int32(4)),
		},
		{
			name: "returns error and does not set replicas when reader fails",
			reader: fake.NewClientWithInterceptors(interceptor.Funcs{
				Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return testErr
				},
			}),
			expectedErr: testErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			statefulSet := &appsv1.StatefulSet{Name: name, Namespace: ns}

			err := ResolveAndSetReplicas(t.Context(), tc.reader, statefulSet, tc.defaultReplicas)
			if tc.expectedErr != nil {
				require.ErrorIs(t, err, tc.expectedErr)
				assert.Nil(t, statefulSet.Spec.Replicas)

				return
			}

			require.NoError(t, err)
			require.NotNil(t, statefulSet.Spec.Replicas)
			assert.Equal(t, *tc.expected, *statefulSet.Spec.Replicas)
		})
	}
}

func TestIsRolloutComplete(t *testing.T) {
	tests := []struct {
		name        string
		statefulSet *appsv1.StatefulSet
		want        bool
	}{
		{
			"nil statefulset",
			nil,
			false,
		},
		{
			"nil spec replicas",
			&appsv1.StatefulSet{
				Status: appsv1.StatefulSetStatus{ReadyReplicas: 2, UpdatedReplicas: 2, AvailableReplicas: 2},
			},
			false,
		},
		{
			"stale observed generation",
			&appsv1.StatefulSet{
				Generation: 2,
				Spec:       appsv1.StatefulSetSpec{Replicas: new(int32(2))},
				Status:     appsv1.StatefulSetStatus{ObservedGeneration: 1, ReadyReplicas: 2, UpdatedReplicas: 2, CurrentRevision: "a", UpdateRevision: "a"},
			},
			false,
		},
		{
			"ready replicas below desired",
			&appsv1.StatefulSet{
				Generation: 2,
				Spec:       appsv1.StatefulSetSpec{Replicas: new(int32(2))},
				Status:     appsv1.StatefulSetStatus{ObservedGeneration: 2, ReadyReplicas: 1, UpdatedReplicas: 2, CurrentRevision: "a", UpdateRevision: "a"},
			},
			false,
		},
		{
			"pending updated replicas",
			&appsv1.StatefulSet{
				Generation: 2,
				Spec:       appsv1.StatefulSetSpec{Replicas: new(int32(2))},
				Status:     appsv1.StatefulSetStatus{ObservedGeneration: 2, ReadyReplicas: 2, UpdatedReplicas: 1, CurrentRevision: "a", UpdateRevision: "a"},
			},
			false,
		},
		{
			"revision not applied yet",
			&appsv1.StatefulSet{
				Generation: 2,
				Spec:       appsv1.StatefulSetSpec{Replicas: new(int32(2))},
				Status:     appsv1.StatefulSetStatus{ObservedGeneration: 2, ReadyReplicas: 2, UpdatedReplicas: 2, CurrentRevision: "a", UpdateRevision: "b"},
			},
			false,
		},
		{
			"partitioned initial deployment complete",
			&appsv1.StatefulSet{
				Generation: 1,
				Spec: appsv1.StatefulSetSpec{
					Replicas: new(int32(3)),
					UpdateStrategy: appsv1.StatefulSetUpdateStrategy{
						Type:          appsv1.RollingUpdateStatefulSetStrategyType,
						RollingUpdate: &appsv1.RollingUpdateStatefulSetStrategy{Partition: new(int32(1))},
					},
				},
				Status: appsv1.StatefulSetStatus{ObservedGeneration: 1, ReadyReplicas: 3, UpdatedReplicas: 3, CurrentRevision: "a", UpdateRevision: "a"},
			},
			true,
		},
		{
			"partitioned upgrade complete",
			&appsv1.StatefulSet{
				Generation: 2,
				Spec: appsv1.StatefulSetSpec{
					Replicas: new(int32(3)),
					UpdateStrategy: appsv1.StatefulSetUpdateStrategy{
						Type:          appsv1.RollingUpdateStatefulSetStrategyType,
						RollingUpdate: &appsv1.RollingUpdateStatefulSetStrategy{Partition: new(int32(1))},
					},
				},
				Status: appsv1.StatefulSetStatus{ObservedGeneration: 2, ReadyReplicas: 3, UpdatedReplicas: 2, CurrentRevision: "b", UpdateRevision: "a"},
			},
			true,
		},
		{
			"partitioned rollout pending",
			&appsv1.StatefulSet{
				Generation: 2,
				Spec: appsv1.StatefulSetSpec{
					Replicas: new(int32(3)),
					UpdateStrategy: appsv1.StatefulSetUpdateStrategy{
						Type:          appsv1.RollingUpdateStatefulSetStrategyType,
						RollingUpdate: &appsv1.RollingUpdateStatefulSetStrategy{Partition: new(int32(1))},
					},
				},
				Status: appsv1.StatefulSetStatus{ObservedGeneration: 2, ReadyReplicas: 3, UpdatedReplicas: 1, CurrentRevision: "b", UpdateRevision: "a"},
			},
			false,
		},
		{
			"ready",
			&appsv1.StatefulSet{
				Generation: 2,
				Spec:       appsv1.StatefulSetSpec{Replicas: new(int32(2))},
				Status:     appsv1.StatefulSetStatus{ObservedGeneration: 2, ReadyReplicas: 2, UpdatedReplicas: 2, CurrentRevision: "a", UpdateRevision: "a"},
			},
			true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, IsRolloutComplete(test.statefulSet))
		})
	}
}
