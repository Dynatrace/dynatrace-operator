// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package imagepullsecret

import (
	"slices"

	dtwebhook "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator"
	corev1 "k8s.io/api/core/v1"
)

func Add(request *dtwebhook.BaseRequest) {
	if request.DynaKube.FF().IsInjectPullSecretReferenceEnabled() {
		for _, secret := range request.DynaKube.CustomPullSecretReferences() {
			if !slices.ContainsFunc(request.Pod.Spec.ImagePullSecrets, func(imagePullSecret corev1.LocalObjectReference) bool {
				return imagePullSecret.Name == secret.Name
			}) {
				request.Pod.Spec.ImagePullSecrets = append(request.Pod.Spec.ImagePullSecrets, secret)
			}
		}
	}
}
