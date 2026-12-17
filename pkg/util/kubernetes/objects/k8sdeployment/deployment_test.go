// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package k8sdeployment

import (
	"context"
	"errors"
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

const ns = "dynatrace"

func createTestDeploymentWithMatchLabels(name, namespace string, annotations, matchLabels map[string]string) *appsv1.Deployment {
	return &appsv1.Deployment{
		Name:        name,
		Namespace:   namespace,
		Annotations: annotations,
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: matchLabels,
			},
		},
	}
}

func TestIsRolloutComplete(t *testing.T) {
	tests := []struct {
		name   string
		deploy *appsv1.Deployment
		want   bool
	}{
		{
			"nil deployment",
			nil,
			false,
		},
		{
			"nil spec replicas",
			&appsv1.Deployment{
				Status: appsv1.DeploymentStatus{Replicas: 2, ReadyReplicas: 2, UpdatedReplicas: 2, AvailableReplicas: 2},
			},
			false,
		},
		{
			"stale observed generation",
			&appsv1.Deployment{
				Generation: 2,
				Spec:       appsv1.DeploymentSpec{Replicas: new(int32(2))},
				Status:     appsv1.DeploymentStatus{Replicas: 2, ReadyReplicas: 2, UpdatedReplicas: 2, AvailableReplicas: 2},
			},
			false,
		},
		{
			"pending new replicas",
			&appsv1.Deployment{
				Spec:   appsv1.DeploymentSpec{Replicas: new(int32(2))},
				Status: appsv1.DeploymentStatus{Replicas: 2, ReadyReplicas: 2, UpdatedReplicas: 1, AvailableReplicas: 2},
			},
			false,
		},
		{
			"pending old replicas",
			&appsv1.Deployment{
				Spec:   appsv1.DeploymentSpec{Replicas: new(int32(2))},
				Status: appsv1.DeploymentStatus{Replicas: 3, ReadyReplicas: 2, UpdatedReplicas: 2, AvailableReplicas: 2},
			},
			false,
		},
		{
			"not enough available replicas",
			&appsv1.Deployment{
				Spec:   appsv1.DeploymentSpec{Replicas: new(int32(2))},
				Status: appsv1.DeploymentStatus{Replicas: 2, ReadyReplicas: 2, UpdatedReplicas: 2, AvailableReplicas: 1},
			},
			false,
		},
		{
			"terminating replicas present",
			&appsv1.Deployment{
				Spec:   appsv1.DeploymentSpec{Replicas: new(int32(2))},
				Status: appsv1.DeploymentStatus{Replicas: 2, ReadyReplicas: 2, UpdatedReplicas: 2, AvailableReplicas: 2, TerminatingReplicas: new(int32(1))},
			},
			false,
		},
		{
			"ready",
			&appsv1.Deployment{
				Spec:   appsv1.DeploymentSpec{Replicas: new(int32(2))},
				Status: appsv1.DeploymentStatus{Replicas: 2, ReadyReplicas: 2, UpdatedReplicas: 2, AvailableReplicas: 2},
			},
			true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, IsRolloutComplete(test.deploy))
		})
	}
}

// GetDeployment returns the Deployment object who is the owner of this pod.
func TestGetDeployment(t *testing.T) {
	trueVar := true

	fakeClient := fake.NewClient(
		&corev1.Pod{
			Name:      "mypod",
			Namespace: ns,
			OwnerReferences: []metav1.OwnerReference{
				{Kind: "ReplicaSet", Name: "myreplicaset", Controller: &trueVar},
			},
		},
		&appsv1.ReplicaSet{
			Name:      "myreplicaset",
			Namespace: ns,
			OwnerReferences: []metav1.OwnerReference{
				{Kind: "Deployment", Name: "mydeployment", Controller: &trueVar},
			},
		},
		&appsv1.Deployment{
			Name:      "mydeployment",
			Namespace: ns,
		},
	)

	deploy, err := GetDeployment(fakeClient, "mypod", "dynatrace")
	require.NoError(t, err)
	assert.Equal(t, "mydeployment", deploy.Name)
	assert.Equal(t, "dynatrace", deploy.Namespace)
}

func TestResolveReplicas(t *testing.T) {
	const name = "test-deployment"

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
			reader:          fake.NewClient(&appsv1.Deployment{Name: name, Namespace: ns, Spec: appsv1.DeploymentSpec{Replicas: new(int32(7))}}),
			defaultReplicas: new(int32(3)),
			expected:        int32(3),
		},
		{
			name:     "returns deployment replicas when found",
			reader:   fake.NewClient(&appsv1.Deployment{Name: name, Namespace: ns, Spec: appsv1.DeploymentSpec{Replicas: new(int32(5))}}),
			expected: int32(5),
		},
		{
			name:     "returns one when deployment has nil replicas",
			reader:   fake.NewClient(&appsv1.Deployment{Name: name, Namespace: ns}),
			expected: int32(1),
		},
		{
			name:     "returns one when deployment is not found",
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
	const name = "test-deployment"

	testErr := errors.New("kube api failure")

	tests := []struct {
		name            string
		reader          client.Reader
		defaultReplicas *int32
		expected        *int32
		expectedErr     error
	}{
		{
			name: "sets replicas from resolved deployment",
			reader: fake.NewClient(&appsv1.Deployment{
				Name: name, Namespace: ns,
				Spec: appsv1.DeploymentSpec{Replicas: new(int32(6))},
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
			deployment := &appsv1.Deployment{Name: name, Namespace: ns}

			err := ResolveAndSetReplicas(t.Context(), tc.reader, deployment, tc.defaultReplicas)
			if tc.expectedErr != nil {
				require.ErrorIs(t, err, tc.expectedErr)
				assert.Nil(t, deployment.Spec.Replicas)

				return
			}

			require.NoError(t, err)
			require.NotNil(t, deployment.Spec.Replicas)
			assert.Equal(t, *tc.expected, *deployment.Spec.Replicas)
		})
	}
}
