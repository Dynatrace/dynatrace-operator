// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package imagepullsecret

import (
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/injection/namespace/bootstrapperconfig"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sconditions"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	dtwebhook "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator"
	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"
)

const (
	testCustomPullSecret = "custom-pull-secret"
	testHelmPullSecret   = "helm-pull-secret"
	testExistingSecret   = "existing-secret"
)

func TestAddWithPullSecretReplicationFF(t *testing.T) {
	tests := []struct {
		name             string
		annotations      map[string]string
		conditionPresent bool
		existingSecrets  []corev1.LocalObjectReference
		expectedSecrets  []corev1.LocalObjectReference
	}{
		{
			name:             "no feature flags set - nothing is added",
			conditionPresent: true,
			expectedSecrets:  nil,
		},
		{
			name: "replication ff enabled, condition present - bootstrapper pull secret is added",
			annotations: map[string]string{
				exp.InjectionPullSecretReplicationKey: "true",
			},
			conditionPresent: true,
			expectedSecrets:  []corev1.LocalObjectReference{{Name: consts.BootstrapperPullSecretName}},
		},
		{
			name: "replication ff enabled, condition missing - nothing is added",
			annotations: map[string]string{
				exp.InjectionPullSecretReplicationKey: "true",
			},
			conditionPresent: false,
			expectedSecrets:  nil,
		},
		{
			name: "replication ff enabled, existing secrets on pod are preserved",
			annotations: map[string]string{
				exp.InjectionPullSecretReplicationKey: "true",
			},
			conditionPresent: true,
			existingSecrets:  []corev1.LocalObjectReference{{Name: testExistingSecret}},
			expectedSecrets: []corev1.LocalObjectReference{
				{Name: testExistingSecret},
				{Name: consts.BootstrapperPullSecretName},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dk := &dynakube.DynaKube{
				Name:        "test-dynakube",
				Namespace:   "dynatrace",
				Annotations: tc.annotations,
				Spec:        dynakube.DynaKubeSpec{},
			}

			if tc.conditionPresent {
				k8sconditions.SetSecretCreated(dk.Conditions(), bootstrapperconfig.PullSecretConditionType, consts.BootstrapperPullSecretName)
			}

			request := &dtwebhook.BaseRequest{
				DynaKube: dk,
				Pod: &corev1.Pod{
					Spec: corev1.PodSpec{
						ImagePullSecrets: tc.existingSecrets,
					},
				},
			}

			Add(request)

			assert.Equal(t, tc.expectedSecrets, request.Pod.Spec.ImagePullSecrets)
		})
	}
}

func TestAddWithPullSecretReferenceFF(t *testing.T) {
	tests := []struct {
		name             string
		annotations      map[string]string
		conditionPresent bool
		customPullSecret string
		helmPullSecret   string
		existingSecrets  []corev1.LocalObjectReference
		expectedSecrets  []corev1.LocalObjectReference
	}{
		{
			name:             "no ff set - nothing is added",
			conditionPresent: true,
			customPullSecret: testCustomPullSecret,
			expectedSecrets:  nil,
		},
		{
			name: "ff enabled, custom pull secret is added",
			annotations: map[string]string{
				exp.InjectPullSecretReferenceKey: "true",
			},
			customPullSecret: testCustomPullSecret,
			expectedSecrets:  []corev1.LocalObjectReference{{Name: testCustomPullSecret}},
		},
		{
			name: "ff enabled, helm pull secret is added",
			annotations: map[string]string{
				exp.InjectPullSecretReferenceKey: "true",
			},
			helmPullSecret:  testHelmPullSecret,
			expectedSecrets: []corev1.LocalObjectReference{{Name: testHelmPullSecret}},
		},
		{
			name: "ff enabled, custom and helm pull secrets are added",
			annotations: map[string]string{
				exp.InjectPullSecretReferenceKey: "true",
			},
			customPullSecret: testCustomPullSecret,
			helmPullSecret:   testHelmPullSecret,
			expectedSecrets: []corev1.LocalObjectReference{
				{Name: testCustomPullSecret},
				{Name: testHelmPullSecret},
			},
		},
		{
			name: "ff enabled, existing secrets on pod are preserved",
			annotations: map[string]string{
				exp.InjectPullSecretReferenceKey: "true",
			},
			customPullSecret: testCustomPullSecret,
			helmPullSecret:   testHelmPullSecret,
			existingSecrets:  []corev1.LocalObjectReference{{Name: testExistingSecret}},
			expectedSecrets: []corev1.LocalObjectReference{
				{Name: testExistingSecret},
				{Name: testCustomPullSecret},
				{Name: testHelmPullSecret},
			},
		},
		{
			name: "ff enabled, no custom pull secrets configured - nothing is added",
			annotations: map[string]string{
				exp.InjectPullSecretReferenceKey: "true",
			},
			expectedSecrets: nil,
		},
		{
			name: "replication has precedence over inject reference FF - bootstrapper secret added instead of custom one",
			annotations: map[string]string{
				exp.InjectionPullSecretReplicationKey: "true",
				exp.InjectPullSecretReferenceKey:      "true",
			},
			customPullSecret: testCustomPullSecret,
			conditionPresent: true,
			expectedSecrets:  []corev1.LocalObjectReference{{Name: consts.BootstrapperPullSecretName}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.helmPullSecret != "" {
				t.Setenv(k8senv.DTOperatorPullSecretEnvName, tc.helmPullSecret)
			}

			dk := &dynakube.DynaKube{
				Name:        "test-dynakube",
				Namespace:   "dynatrace",
				Annotations: tc.annotations,
				Spec: dynakube.DynaKubeSpec{
					CustomPullSecret: tc.customPullSecret,
				},
			}

			if tc.conditionPresent {
				k8sconditions.SetSecretCreated(dk.Conditions(), bootstrapperconfig.PullSecretConditionType, consts.BootstrapperPullSecretName)
			}

			request := &dtwebhook.BaseRequest{
				DynaKube: dk,
				Pod: &corev1.Pod{
					Spec: corev1.PodSpec{
						ImagePullSecrets: tc.existingSecrets,
					},
				},
			}

			Add(request)

			assert.Equal(t, tc.expectedSecrets, request.Pod.Spec.ImagePullSecrets)
		})
	}
}
