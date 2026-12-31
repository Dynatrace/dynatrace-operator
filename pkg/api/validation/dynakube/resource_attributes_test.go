// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/otlp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// makeStringMapWithPrefix creates a map with n unique entries using keys prefixed by the given prefix.
func makeStringMapWithPrefix(prefix string, n int) map[string]string {
	m := make(map[string]string, n)
	for i := range n {
		key := fmt.Sprintf("%s%d", prefix, i)
		m[key] = key
	}

	return m
}

func TestResourceAttributesValidation(t *testing.T) {
	t.Run("no warning when all counts are within limit", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: makeStringMapWithPrefix("g", 6),
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{
						// 4 additional non-overlapping keys → merged = 10 (≤ limit)
						AdditionalResourceAttributes: makeStringMapWithPrefix("a", 4),
					},
				},
				OTLPExporterConfiguration: &otlp.ExporterConfigurationSpec{
					// 4 additional non-overlapping keys → merged = 10 (≤ limit)
					AdditionalResourceAttributes: makeStringMapWithPrefix("o", 4),
				},
			},
		}
		assertAllowedWithoutWarnings(t, dk)
	})

	t.Run("global warning fires when global count exceeds limit", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: makeStringMapWithPrefix("g", 11),
			},
		}
		// global>10 → globalResourceAttributesExceedsLimit fires;
		// no component additionalResourceAttributes configured → component validators do not fire
		warnings, _ := assertAllowed(t, dk)
		assert.Len(t, warnings, 1)
		assert.Contains(t, warnings, fmt.Sprintf(warningGlobalResourceAttributesExceedsLimit, 11))
	})

	t.Run("no global warning when global count equals limit", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: makeStringMapWithPrefix("g", 10),
			},
		}
		assertAllowedWithoutWarnings(t, dk)
	})

	t.Run("component warning when global within limit but component merged count exceeds limit", func(t *testing.T) {
		// global: 6 keys (g0..g5); additional: 5 distinct keys (a0..a4) → merged = 11 > 10
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: makeStringMapWithPrefix("g", 6),
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{
						AdditionalResourceAttributes: makeStringMapWithPrefix("a", 5),
					},
				},
			},
		}
		warnings, _ := assertAllowed(t, dk)
		assert.Len(t, warnings, 1)
		assert.Contains(t, warnings, fmt.Sprintf(warningOneAgentResourceAttributesExceedsLimit, 11))
	})

	t.Run("both global and component warning when both exceed limit", func(t *testing.T) {
		// global: 11 keys → global warning;
		// oneAgent additional: 1 non-overlapping key → merged = 12 > 10 → oneAgent warning;
		// no OTLP additionalResourceAttributes → OTLP validator does not fire
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: makeStringMapWithPrefix("g", 11),
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{
						AdditionalResourceAttributes: makeStringMapWithPrefix("a", 1),
					},
				},
			},
		}
		warnings, _ := assertAllowed(t, dk)
		assert.Len(t, warnings, 2)
		assert.Contains(t, warnings, fmt.Sprintf(warningGlobalResourceAttributesExceedsLimit, 11))
		assert.Contains(t, warnings, fmt.Sprintf(warningOneAgentResourceAttributesExceedsLimit, 12))
	})

	t.Run("multiple components each exceeding threshold independently emit one warning each", func(t *testing.T) {
		// global: 6 (g0..g5); oneAgent additional: 5 (a0..a4) → merged=11; otlp additional: 5 (o0..o4) → merged=11
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: makeStringMapWithPrefix("g", 6),
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{
						AdditionalResourceAttributes: makeStringMapWithPrefix("a", 5),
					},
				},
				OTLPExporterConfiguration: &otlp.ExporterConfigurationSpec{
					AdditionalResourceAttributes: makeStringMapWithPrefix("o", 5),
				},
			},
		}
		warnings, _ := assertAllowed(t, dk)
		assert.Len(t, warnings, 2)
		assert.Contains(t, warnings, fmt.Sprintf(warningOneAgentResourceAttributesExceedsLimit, 11))
		assert.Contains(t, warnings, fmt.Sprintf(warningOTLPResourceAttributesExceedsLimit, 11))
	})

	t.Run("overlapping keys between global and additional dedup keeps merged count within limit", func(t *testing.T) {
		// 3 global keys + 3 additional where 2 overlap (g0, g1 shared; a0 unique) → merged = 4 (≤ limit)
		global := map[string]string{"g0": "global", "g1": "global", "g2": "global"}
		additional := map[string]string{"g0": "additional", "g1": "additional", "a0": "additional"}

		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: global,
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{
						AdditionalResourceAttributes: additional,
					},
				},
			},
		}
		assertAllowedWithoutWarnings(t, dk)
	})

	t.Run("OTLP warning only when OTLP component merged count exceeds limit", func(t *testing.T) {
		// global: 6 (g0..g5); otlp additional: 5 (o0..o4) → merged = 11 > 10
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: makeStringMapWithPrefix("g", 6),
				OTLPExporterConfiguration: &otlp.ExporterConfigurationSpec{
					AdditionalResourceAttributes: makeStringMapWithPrefix("o", 5),
				},
			},
		}
		warnings, _ := assertAllowed(t, dk)
		assert.Len(t, warnings, 1)
		assert.Contains(t, warnings, fmt.Sprintf(warningOTLPResourceAttributesExceedsLimit, 11))
	})
}

func TestValidateResourceAttributeMap(t *testing.T) {
	tests := []struct {
		name        string
		attrs       map[string]string
		expectEmpty bool
	}{
		{
			name:        "nil map is valid",
			attrs:       nil,
			expectEmpty: true,
		},
		{
			name:        "empty map is valid",
			attrs:       map[string]string{},
			expectEmpty: true,
		},
		{
			name:        "simple key and value are valid",
			attrs:       map[string]string{"team": "platform"},
			expectEmpty: true,
		},
		{
			name:        "qualified key with prefix is valid",
			attrs:       map[string]string{"app.kubernetes.io/name": "my-app"},
			expectEmpty: true,
		},
		{
			name:        "key with spaces is invalid",
			attrs:       map[string]string{"my key": "value"},
			expectEmpty: false,
		},
		{
			name:        "key with special characters is invalid",
			attrs:       map[string]string{"my!key": "value"},
			expectEmpty: false,
		},
		{
			name: "customer example values are valid",
			attrs: map[string]string{
				"dt.security_context": `v2\test\custom\resource`,
				"foobar":              "v2/confidential/team/team-1/environment-6",
				"foofoobarbar":        "aws-euwest2/team_1",
				"quoted":              `Hello my "foobar" friend`,
				"backslashes":         `Here\are\some\bits`,
			},
			expectEmpty: true,
		},
		{
			name:        "value with special printable ASCII characters is valid",
			attrs:       map[string]string{"team": ` !"#%&'()*+-./:;<>?@[\]^_{|}~`},
			expectEmpty: true,
		},
		{
			name:        "empty value is valid",
			attrs:       map[string]string{"team": ""},
			expectEmpty: true,
		},
		{
			name:        "value with exactly 255 chars is valid",
			attrs:       map[string]string{"team": strings.Repeat("a", 255)},
			expectEmpty: true,
		},
		{
			name:        "value with comma is invalid",
			attrs:       map[string]string{"team": "a,b"},
			expectEmpty: false,
		},
		{
			name:        "value with equals sign is invalid",
			attrs:       map[string]string{"team": "a=b"},
			expectEmpty: false,
		},
		{
			name:        "value with kubelet env var reference is invalid",
			attrs:       map[string]string{"team": "n-$(K8S_NODE_NAME)"},
			expectEmpty: false,
		},
		{
			name:        "value with collector env var reference is invalid",
			attrs:       map[string]string{"team": "h-${env:HOSTNAME}"},
			expectEmpty: false,
		},
		{
			name:        "value with plain dollar sign is invalid",
			attrs:       map[string]string{"team": "price-$5"},
			expectEmpty: false,
		},
		{
			name:        "value with newline is invalid",
			attrs:       map[string]string{"team": "a\nb"},
			expectEmpty: false,
		},
		{
			name:        "value with tab is invalid",
			attrs:       map[string]string{"team": "a\tb"},
			expectEmpty: false,
		},
		{
			name:        "value with non-ASCII character is invalid",
			attrs:       map[string]string{"team": "plattform-ä"},
			expectEmpty: false,
		},
		{
			name:        "value longer than 255 chars is invalid",
			attrs:       map[string]string{"team": strings.Repeat("a", 256)},
			expectEmpty: false,
		},
		{
			name:        "multiple violations are all reported",
			attrs:       map[string]string{"Bad Key": "bad value!"},
			expectEmpty: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validateResourceAttributeMap(tt.attrs)
			if tt.expectEmpty {
				assert.Empty(t, result)
			} else {
				assert.NotEmpty(t, result)
			}
		})
	}
}

func TestValidateResourceAttributeValue(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		expected []string
	}{
		{name: "valid value", value: `v2\test "x"`, expected: nil},
		{name: "too long", value: strings.Repeat("a", 256), expected: []string{"must be no more than 255 characters"}},
		{name: "comma", value: "a,b", expected: []string{`must not contain ',' (allowed are printable ASCII characters except ',', '=' and '$')`}},
		{name: "dollar", value: "a$(FOO)b$$", expected: []string{`must not contain '$' (allowed are printable ASCII characters except ',', '=' and '$')`}},
		{name: "each invalid char reported once", value: "a=b=c\n", expected: []string{`must not contain '=' '\n' (allowed are printable ASCII characters except ',', '=' and '$')`}},
		{name: "non-ASCII", value: "ä", expected: []string{`must not contain 'ä' (allowed are printable ASCII characters except ',', '=' and '$')`}},
		{name: "null byte", value: "a\x00", expected: []string{`must not contain '\x00' (allowed are printable ASCII characters except ',', '=' and '$')`}},
		{
			name:  "length and characters are both reported",
			value: strings.Repeat("a", 255) + ",",
			expected: []string{
				"must be no more than 255 characters",
				`must not contain ',' (allowed are printable ASCII characters except ',', '=' and '$')`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, validateResourceAttributeValue(tt.value))
		})
	}
}

func TestResourceAttributesSyntaxValidation(t *testing.T) {
	t.Run("customer example values are accepted", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL: testAPIURL,
				ResourceAttributes: map[string]string{
					"dt.security_context": `v2\test\custom\resource`,
					"foobar":              "v2/confidential/team/team-1/environment-6",
					"foofoobarbar":        "aws-euwest2/team_1",
				},
			},
		}
		assertAllowedWithoutWarnings(t, dk)
	})

	t.Run("valid global attributes are accepted", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"team": "platform", "env": "dev"},
			},
		}
		assertAllowedWithoutWarnings(t, dk)
	})

	t.Run("invalid global attribute key is denied", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"Invalid Key": "value"},
			},
		}
		assertDenied(t, []string{"spec.resourceAttributes contains invalid entries"}, dk)
	})

	t.Run("invalid global attribute value is denied", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"team": "a,b"},
			},
		}
		assertDenied(t, []string{"spec.resourceAttributes contains invalid entries"}, dk)
	})

	t.Run("invalid oneAgent additionalResourceAttributes key is denied", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL: testAPIURL,
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{
						AdditionalResourceAttributes: map[string]string{"Invalid Key": "value"},
					},
				},
			},
		}
		assertDenied(t, []string{"spec.oneAgent.*.additionalResourceAttributes contains invalid entries"}, dk)
	})

	t.Run("invalid OTLP additionalResourceAttributes value is denied", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL: testAPIURL,
				OTLPExporterConfiguration: &otlp.ExporterConfigurationSpec{
					AdditionalResourceAttributes: map[string]string{"team": "a,b"},
				},
			},
		}
		assertDenied(t, []string{"spec.otlpExporterConfiguration.additionalResourceAttributes contains invalid entries"}, dk)
	})

	t.Run("'$' in global and component attribute values is denied", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"node": "n-$(K8S_NODE_NAME)"},
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{
						AdditionalResourceAttributes: map[string]string{"host": "h-${env:HOSTNAME}"},
					},
				},
				OTLPExporterConfiguration: &otlp.ExporterConfigurationSpec{
					AdditionalResourceAttributes: map[string]string{"cost": "$5"},
				},
			},
		}
		assertDenied(t, []string{
			"spec.resourceAttributes contains invalid entries",
			"spec.oneAgent.*.additionalResourceAttributes contains invalid entries",
			"spec.otlpExporterConfiguration.additionalResourceAttributes contains invalid entries",
		}, dk)
	})

	t.Run("no component additional attributes configured - invalid global does not bleed into component error", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"Invalid Key": "value"},
			},
		}
		_, err := runValidators(t, dk)
		require.ErrorContains(t, err, "spec.resourceAttributes contains invalid entries")
		assert.NotContains(t, err.Error(), "spec.oneAgent")
		assert.NotContains(t, err.Error(), "spec.otlpExporterConfiguration")
	})
}

func TestResourceAttributesSanitizationValidation(t *testing.T) {
	t.Run("valid keys produce no warning and no error", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"k8s.pod.name": "val", "dt.security_context": "high"},
			},
		}
		assertAllowedWithoutWarnings(t, dk)
	})

	t.Run("global key with slash produces warning", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"foo/bar": "val"},
			},
		}
		warnings, err := assertAllowed(t, dk)
		require.NoError(t, err)
		assert.Len(t, warnings, 1)
		assert.Contains(t, warnings[0], `"foo/bar" will be renamed to "foo_bar"`)
		assert.Contains(t, warnings[0], "spec.resourceAttributes")
	})

	t.Run("global key with uppercase letters is accepted unchanged", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"My.Key": "val"},
			},
		}
		assertAllowedWithoutWarnings(t, dk)
	})

	t.Run("global key with uppercase letters and slash keeps its case in the rename warning", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"foo/Bar": "val"},
			},
		}
		warnings, err := assertAllowed(t, dk)
		require.NoError(t, err)
		assert.Len(t, warnings, 1)
		assert.Contains(t, warnings[0], `"foo/Bar" will be renamed to "foo_Bar"`)
	})

	t.Run("global keys that differ only in case are distinct keys", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"Team": "v1", "team": "v2"},
			},
		}
		assertAllowedWithoutWarnings(t, dk)
	})

	t.Run("global key that sanitizes to empty string is an error", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"///": "val"},
			},
		}
		assertDenied(t, []string{`"///" will be dropped`, "spec.resourceAttributes"}, dk)
	})

	t.Run("global keys that collide after sanitization is an error", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"foo/bar": "v1", "foo_bar": "v2"},
			},
		}
		assertDenied(t, []string{`"foo/bar"`, `"foo_bar"`, "both sanitize to", "spec.resourceAttributes"}, dk)
	})

	t.Run("oneAgent key with slash produces warning", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL: testAPIURL,
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{
						AdditionalResourceAttributes: map[string]string{"foo/bar": "val"},
					},
				},
			},
		}
		warnings, err := assertAllowed(t, dk)
		require.NoError(t, err)
		assert.Len(t, warnings, 1)
		assert.Contains(t, warnings[0], `"foo/bar" will be renamed to "foo_bar"`)
		assert.Contains(t, warnings[0], "spec.oneAgent.*.additionalResourceAttributes")
	})

	t.Run("oneAgent key that sanitizes to empty string is an error", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL: testAPIURL,
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{
						AdditionalResourceAttributes: map[string]string{"///": "val"},
					},
				},
			},
		}
		assertDenied(t, []string{`"///" will be dropped`, "spec.oneAgent.*.additionalResourceAttributes"}, dk)
	})

	t.Run("OTLP key with slash produces warning", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL: testAPIURL,
				OTLPExporterConfiguration: &otlp.ExporterConfigurationSpec{
					AdditionalResourceAttributes: map[string]string{"foo/bar": "val"},
				},
			},
		}
		warnings, err := assertAllowed(t, dk)
		require.NoError(t, err)
		assert.Len(t, warnings, 1)
		assert.Contains(t, warnings[0], `"foo/bar" will be renamed to "foo_bar"`)
		assert.Contains(t, warnings[0], "spec.otlpExporterConfiguration.additionalResourceAttributes")
	})

	t.Run("OTLP keys that collide after sanitization is an error", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL: testAPIURL,
				OTLPExporterConfiguration: &otlp.ExporterConfigurationSpec{
					AdditionalResourceAttributes: map[string]string{"foo/bar": "v1", "foo_bar": "v2"},
				},
			},
		}
		assertDenied(t, []string{`"foo/bar"`, `"foo_bar"`, "both sanitize to", "spec.otlpExporterConfiguration.additionalResourceAttributes"}, dk)
	})

	t.Run("global key and OTLP key that collide after sanitization is an error", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"foo/bar": "v1"},
				OTLPExporterConfiguration: &otlp.ExporterConfigurationSpec{
					AdditionalResourceAttributes: map[string]string{"foo_bar": "v2"},
				},
			},
		}
		assertDenied(t, []string{`"foo/bar"`, `"foo_bar"`, "both sanitize to", "spec.otlpExporterConfiguration.additionalResourceAttributes"}, dk)
	})

	t.Run("global key and oneAgent key that collide after sanitization is an error", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"foo/bar": "v1"},
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{
						AdditionalResourceAttributes: map[string]string{"foo_bar": "v2"},
					},
				},
			},
		}
		assertDenied(t, []string{`"foo/bar"`, `"foo_bar"`, "both sanitize to", "spec.oneAgent.*.additionalResourceAttributes"}, dk)
	})

	t.Run("key that exceeds 63 chars after sanitization is an error", func(t *testing.T) {
		// 64-char key: valid as a label name before sanitization but too long as an annotation name segment
		longKey := strings.Repeat("a", 64)
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{longKey: "val"},
			},
		}
		assertDenied(t, []string{longKey, "exceeds the 63-character annotation name-segment limit", "spec.resourceAttributes"}, dk)
	})

	t.Run("qualified label key that exceeds 63 chars after sanitization is an error", func(t *testing.T) {
		// "some.prefix.example.com/name" is a valid label key; after sanitization "/" becomes "_"
		// producing a single 63+-char name segment that is too long for an annotation.
		prefix := strings.Repeat("a", 55)            // 55-char prefix + "/" + "name" = 60 chars (valid label key)
		key := prefix + "/" + strings.Repeat("b", 9) // 55 + 1 + 9 = 65 chars total; sanitized = 64 chars > 63
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{key: "val"},
			},
		}
		assertDenied(t, []string{"exceeds the 63-character annotation name-segment limit", "spec.resourceAttributes"}, dk)
	})

	t.Run("no oneAgent additionalResourceAttributes — sanitization validators do not fire", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			ObjectMeta: defaultDynakubeObjectMeta,
			Spec: dynakube.DynaKubeSpec{
				APIURL:             testAPIURL,
				ResourceAttributes: map[string]string{"k8s.pod.name": "val"},
			},
		}
		assertAllowedWithoutWarnings(t, dk)
	})
}
