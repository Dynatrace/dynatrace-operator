// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"context"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
)

const (
	errorPullSecretReplicationFFNotAllowedWithoutCustomPullSecret = `The "pull-secret-replication" feature flag requires a custom pull secret. Set "spec.customPullSecret" in the DynaKube or "customPullSecret" in the operator's Helm values.yaml.`
)

func pullSecretReplicationFFNotAllowedWithoutCustomPullSecret(ctx context.Context, dv *Validator, dk *dynakube.DynaKube) string {
	if !dk.FF().IsPullSecretReplicationEnabled() || len(dk.CustomPullSecretReferences()) > 0 {
		return ""
	}

	return errorPullSecretReplicationFFNotAllowedWithoutCustomPullSecret
}
