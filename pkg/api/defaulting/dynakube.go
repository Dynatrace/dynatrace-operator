// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package defaulting

import (
	"cmp"
	"context"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

const networkZonePrefix = "k8s-"

type dkDefaulter struct {
	clusterUID string
}

func newDKDefaulter(clusterUID types.UID) *dkDefaulter {
	return &dkDefaulter{clusterUID: string(clusterUID)}
}

var _ admission.Defaulter[*dynakube.DynaKube] = &dkDefaulter{}

// Default applies all defaulting rules to the DynaKube.
func (d *dkDefaulter) Default(ctx context.Context, dk *dynakube.DynaKube) error {
	for _, rule := range d.rules() {
		if err := rule(ctx, dk); err != nil {
			return err
		}
	}

	return nil
}

func (d *dkDefaulter) rules() []func(context.Context, *dynakube.DynaKube) error {
	return []func(context.Context, *dynakube.DynaKube) error{
		d.defaultNetworkZone,
		// next rule
	}
}

// defaultNetworkZone defaults spec.operatorManagedNetworkZone if spec.networkZone is not set.
// A missing section is only defaulted if the DynaKube has a routing ActiveGate,
// a partially configured section is always completed.
func (d *dkDefaulter) defaultNetworkZone(ctx context.Context, dk *dynakube.DynaKube) error {
	_, log := logd.NewFromContext(ctx, "dynakube-defaulting")

	if dk.Spec.NetworkZone != "" {
		return nil
	}

	if dk.Spec.OperatorManagedNetworkZone == nil && !dk.Spec.ActiveGate.IsRoutingEnabled() {
		return nil
	}

	zone := cmp.Or(dk.Spec.OperatorManagedNetworkZone, &dynakube.OperatorManagedNetworkZone{})

	if zone.ID == "" {
		zone.ID = networkZonePrefix + d.clusterUID
	}

	zone.FallbackMode = cmp.Or(zone.FallbackMode, dynakube.NZFallbackModeDefault)
	dk.Spec.OperatorManagedNetworkZone = zone

	log.Info("defaulted operator managed network zone", "id", zone.ID, "fallbackMode", zone.FallbackMode)

	return nil
}
