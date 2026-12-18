// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
)

func TestConflictingNetworkZones(t *testing.T) {
	t.Run("both network zone modes are denied", func(t *testing.T) {
		assertDenied(t, []string{errorConflictingNetworkZones}, &dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				APIURL:                     testAPIURL,
				NetworkZone:                "zone",
				OperatorManagedNetworkZone: &dynakube.OperatorManagedNetworkZone{ID: "k8s-uid"},
			},
		})
	})

	t.Run("only user-managed network zone is allowed", func(t *testing.T) {
		assertAllowed(t, &dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{APIURL: testAPIURL, NetworkZone: "default"},
		})
	})

	t.Run("only operator-managed network zone is allowed", func(t *testing.T) {
		assertAllowed(t, &dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				APIURL:                     testAPIURL,
				OperatorManagedNetworkZone: &dynakube.OperatorManagedNetworkZone{ID: "k8s-uid", FallbackMode: dynakube.NZFallbackModeNone},
			},
		})
	})
}

func TestInvalidOperatorManagedNetworkZone(t *testing.T) {
	t.Run("default id is denied", func(t *testing.T) {
		assertDenied(t, []string{errorDefaultOperatorManagedZoneID}, &dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				APIURL:                     testAPIURL,
				OperatorManagedNetworkZone: &dynakube.OperatorManagedNetworkZone{ID: "default"},
			},
		})
	})

	t.Run("id with control characters is denied", func(t *testing.T) {
		for _, id := range []string{"a\nb", "a\tb", "a\rb", "a\x00b"} {
			assertDenied(t, []string{errorInvalidOperatorManagedZoneID}, &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					APIURL:                     testAPIURL,
					OperatorManagedNetworkZone: &dynakube.OperatorManagedNetworkZone{ID: id},
				},
			})
		}
	})

	t.Run("empty id is allowed", func(t *testing.T) {
		assertAllowed(t, &dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				APIURL:                     testAPIURL,
				OperatorManagedNetworkZone: &dynakube.OperatorManagedNetworkZone{},
			},
		})
	})
}
