// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package networkzone

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/status"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/core"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/settings"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/token"
	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sconditions"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/tenant/optionalscope"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	conditionType                 = "OperatorManagedNZReady"
	reasonInsufficientPermissions = "InsufficientPermissions"
)

var ErrNotReady = errors.New("operator managed network zone is not ready")

// IsReady checks if the DynaKube condition indicates that downstream consumers can use the network zone.
func IsReady(dk *dynakube.DynaKube) bool {
	cond := meta.FindStatusCondition(dk.Status.Conditions, conditionType)

	return cond == nil || cond.Status == metav1.ConditionTrue || cond.Reason == reasonInsufficientPermissions
}

type Reconciler struct{}

// Reconcile ensures that the operator managed network zone has the expected state.
func (r *Reconciler) Reconcile(ctx context.Context, client settings.Client, dk *dynakube.DynaKube) error {
	if dk.Spec.OperatorManagedNetworkZone == nil {
		meta.RemoveStatusCondition(&dk.Status.Conditions, conditionType)

		return nil
	}

	ctx, logger := logd.NewFromContext(ctx, "networkzone", "nzID", dk.Spec.OperatorManagedNetworkZone.ID)

	if !optionalscope.IsAvailable(dk, token.ScopeSettingsRead) || !optionalscope.IsAvailable(dk, token.ScopeSettingsWrite) {
		setErrorCondition(dk, reasonInsufficientPermissions, "missing settings read/write permissions")
		logger.Debug("skipping due to missing optional token scopes")

		return nil
	}

	desiredNZ := settings.NetworkZone{
		ID:           dk.Spec.OperatorManagedNetworkZone.ID,
		FallbackMode: settings.NetworkZoneFallbackMode(dk.Spec.OperatorManagedNetworkZone.FallbackMode),
		Description:  dk.Status.KubeSystemUUID,
	}

	actualNZ, err := client.GetNetworkZone(ctx, dk.Spec.OperatorManagedNetworkZone.ID)
	if err != nil || needsUpdate(desiredNZ, actualNZ) {
		switch core.StatusCode(err) {
		case 0, http.StatusNotFound:
			// Continue with either creating the zone or keeping it up-to-date
		case http.StatusBadRequest:
			setErrorCondition(dk, reasonInsufficientPermissions, "not allowed because network zones are disabled")
			logger.Debug("cannot read network zone because the feature is disabled")

			return nil
		case http.StatusForbidden:
			setErrorCondition(dk, reasonInsufficientPermissions, "missing settings read permission")
			logger.Debug("cannot read network zone due to missing token permissions")

			return nil
		default:
			setErrorCondition(dk, k8sconditions.DynatraceAPIErrorReason, safeUnwrap(err).Error())

			return fmt.Errorf("get network zone %s: %w", dk.Spec.OperatorManagedNetworkZone.ID, err)
		}

		if actualNZ.Description != "" && actualNZ.Description != desiredNZ.Description {
			logger.Info("network zone is owned by a different cluster", "clusterID", actualNZ.Description)
		}

		if _, err := client.CreateNetworkZone(ctx, desiredNZ); err != nil {
			switch core.StatusCode(err) {
			case http.StatusBadRequest:
				setErrorCondition(dk, reasonInsufficientPermissions, "not allowed because network zones are disabled")
				logger.Debug("cannot write network zone because the feature is disabled")

				return nil
			case http.StatusForbidden:
				setErrorCondition(dk, reasonInsufficientPermissions, "missing settings write permission")
				logger.Debug("cannot write network zone due to missing token permissions")

				return nil
			default:
				setErrorCondition(dk, k8sconditions.DynatraceAPIErrorReason, safeUnwrap(err).Error())

				return fmt.Errorf("write network zone %s: %w", dk.Spec.OperatorManagedNetworkZone.ID, err)
			}
		}

		if actualNZ.ID == "" {
			logger.Info("created network zone")
		} else {
			logger.Info("updated network zone")
		}
	}

	meta.SetStatusCondition(&dk.Status.Conditions, metav1.Condition{
		Type:               conditionType,
		Status:             metav1.ConditionTrue,
		ObservedGeneration: dk.Generation,
		Reason:             status.ReasonAvailable,
		Message:            "network zone reconciled",
	})

	return nil
}

func needsUpdate(expect, got settings.NetworkZone) bool {
	return expect.FallbackMode != got.FallbackMode || expect.Description != got.Description || len(got.AlternativeZones) > 0
}

func setErrorCondition(dk *dynakube.DynaKube, reason, message string) {
	meta.SetStatusCondition(&dk.Status.Conditions, metav1.Condition{
		Type:               conditionType,
		Status:             metav1.ConditionFalse,
		ObservedGeneration: dk.Generation,
		Reason:             reason,
		Message:            message,
	})
}

// safeUnwrap returns the innermost wrapped error for cleaner condition messages.
func safeUnwrap(err error) error {
	for u := errors.Unwrap(err); u != nil; u = errors.Unwrap(err) {
		err = u
	}

	return err
}
