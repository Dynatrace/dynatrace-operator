// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package imagepullsecret

import (
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/injection/namespace/bootstrapperconfig"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8spullsecret"
	dtwebhook "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
)

func Add(request *dtwebhook.BaseRequest) {
	// "pull-secret-replication" FF has precedence over "inject-pull-secret-reference" FF
	if request.DynaKube.FF().IsPullSecretReplicationEnabled() {
		// no condition means no custom pull secret is configured
		if meta.FindStatusCondition(*request.DynaKube.Conditions(), bootstrapperconfig.PullSecretConditionType) != nil {
			k8spullsecret.Add(&request.Pod.Spec, corev1.LocalObjectReference{Name: consts.BootstrapperPullSecretName})
		}
	} else if request.DynaKube.FF().IsInjectPullSecretReferenceEnabled() {
		for _, secret := range request.DynaKube.CustomPullSecretReferences() {
			k8spullsecret.Add(&request.Pod.Spec, secret)
		}
	}
}
