// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package k8spullsecret

import (
	"slices"

	corev1 "k8s.io/api/core/v1"
)

func Add(podSpec *corev1.PodSpec, pullSecretReference corev1.LocalObjectReference) {
	if !slices.ContainsFunc(podSpec.ImagePullSecrets, func(imagePullSecret corev1.LocalObjectReference) bool {
		return imagePullSecret.Name == pullSecretReference.Name
	}) {
		podSpec.ImagePullSecrets = append(podSpec.ImagePullSecrets, pullSecretReference)
	}
}
