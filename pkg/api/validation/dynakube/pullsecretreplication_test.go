// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
)

func TestFF(t *testing.T) {
	testCases := []struct {
		name                 string
		ff                   bool
		specCustomPullSecret string
		helmCustomPullSecret string
		valid                bool
	}{
		{
			"pull secret replication ff disabled, no customPullSecret",
			false,
			"",
			"",
			true,
		},
		{
			"pull secret replication ff enabled, no customPullSecret",
			true,
			"",
			"",
			false,
		},
		{
			"pull secret replication ff enabled, spec.customPullSecret defined",
			true,
			"pull-secret",
			"",
			true,
		},
		{
			"pull secret replication ff enabled, helm.customPullSecret defined",
			true,
			"",
			"pull-secret",
			true,
		},
		{
			"pull secret replication ff enabled, spec.customPullSecret and helm.customPullSecret defined",
			true,
			"pull-secret",
			"pull-secret",
			true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			dk := &dynakube.DynaKube{
				Name: "test",
				Spec: dynakube.DynaKubeSpec{
					APIURL:           testAPIURL,
					CustomPullSecret: tc.specCustomPullSecret,
				},
			}
			if tc.ff {
				dk.Annotations = map[string]string{
					exp.InjectionPullSecretReplicationKey: "true",
				}
			}
			if tc.helmCustomPullSecret != "" {
				t.Setenv(k8senv.DTOperatorPullSecretEnvName, tc.helmCustomPullSecret)
			}

			if tc.valid {
				assertAllowedWithoutWarnings(t, dk)
			} else {
				assertDenied(t, []string{errorPullSecretReplicationFFNotAllowedWithoutCustomPullSecret}, dk)
			}
		})
	}
}
