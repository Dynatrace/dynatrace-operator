// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"context"
	"strings"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/sanitize"
)

const (
	errorConflictingNetworkZones      = "The DynaKube's specification sets both `networkZone` and `operatorManagedNetworkZone`. Only one of them can be set, remove `operatorManagedNetworkZone` to use your own network zone, or remove `networkZone` to let the operator manage it."
	errorDefaultOperatorManagedZoneID = "The DynaKube's specification sets `operatorManagedNetworkZone.id` to \"default\". Use `networkZone: default` to opt out of the automatic network zones."
	errorInvalidOperatorManagedZoneID = "The DynaKube's specification sets `operatorManagedNetworkZone.id` with a newline, tab, carriage return or null character."
)

func conflictingNetworkZones(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	if dk.Spec.NetworkZone != "" && dk.Spec.OperatorManagedNetworkZone != nil {
		return errorConflictingNetworkZones
	}

	return ""
}

func invalidOperatorManagedNetworkZone(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	zone := dk.Spec.OperatorManagedNetworkZone
	if zone == nil {
		return ""
	}

	if zone.ID == dynakube.NetworkZoneDefault {
		return errorDefaultOperatorManagedZoneID
	}

	if strings.ContainsAny(zone.ID, sanitize.InvalidCommandLineCharset) {
		return errorInvalidOperatorManagedZoneID
	}

	return ""
}
