// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package resourceattributes

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

func TestSanitizeValue(t *testing.T) {
	t.Run("empty string is unchanged", func(t *testing.T) {
		assert.Empty(t, sanitizeValue(""))
	})

	t.Run("plain alphanum string is unchanged", func(t *testing.T) {
		assert.Equal(t, "hello", sanitizeValue("hello"))
	})

	envRefCases := []struct {
		name     string
		input    string
		expected string
	}{
		{"K8S_PODNAME (allowlisted) => no changes", "$(K8S_PODNAME)", "$(K8S_PODNAME)"},
		{"K8S_PODUID (allowlisted) => no changes", "$(K8S_PODUID)", "$(K8S_PODUID)"},
		{"K8S_NODE_NAME (allowlisted) => no changes", "$(K8S_NODE_NAME)", "$(K8S_NODE_NAME)"},
		{"DT_API_TOKEN (not allowlisted) => encoded", "$(DT_API_TOKEN)", "%24%28DT_API_TOKEN%29"},
		{"lowercase name (case-sensitive) => encoded", "$(k8s_podname)", "%24%28k8s_podname%29"},
		{"whitespace inside parens => encoded", "$( K8S_PODNAME )", "%24%28%20K8S_PODNAME%20%29"},
		{"chars before $(...) (not anchored) => encoded", "helloo$(K8S_PODNAME)", "helloo%24%28K8S_PODNAME%29"},
		{"chars after $(...) (not anchored) => encoded", "$(K8S_PODNAME)byeee", "%24%28K8S_PODNAME%29byeee"},
		{"nested reference => encoded", "$($(K8S_PODNAME))", "%24%28%24%28K8S_PODNAME%29%29"},
		{"missing ')' at the end => encoded", "$(K8S_PODNAME", "%24%28K8S_PODNAME"},
		{"unknown name => encoded", "$(UNKNOWN_VAR)", "%24%28UNKNOWN_VAR%29"},
	}
	for _, tc := range envRefCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, sanitizeValue(tc.input))
		})
	}

	t.Run("spaces are encoded as %20, not as + (+ is a literal character in OTel)", func(t *testing.T) {
		assert.Equal(t, "hello%20world", sanitizeValue("hello world"))
	})

	t.Run("literal plus sign is encoded as %2B", func(t *testing.T) {
		assert.Equal(t, "a%2Bb", sanitizeValue("a+b"))
	})

	t.Run("comma is encoded (would break key=value,key=value format)", func(t *testing.T) {
		assert.Equal(t, "a%2Cb", sanitizeValue("a,b"))
	})

	t.Run("equals sign is encoded (would break key=value format)", func(t *testing.T) {
		assert.Equal(t, "a%3Db", sanitizeValue("a=b"))
	})

	encodeOnlyCases := []struct {
		name     string
		input    string
		expected string
	}{
		{"valid %XX sequence is not decoded", "a%41b%20c", "a%2541b%2520c"},
		{"incomplete percent sequence", "100%", "100%25"},
		{"invalid percent sequence followed by +", "50%+off", "50%25%2Boff"},
		{"encoded percent sign is not decoded", "%25", "%2525"},
		{"backslash and double quote", `C:\Program Files\agent "x"`, "C%3A%5CProgram%20Files%5Cagent%20%22x%22"},
		{"slash", "v2/team_1", "v2%2Fteam_1"},
		{"unreserved characters are kept", "a-b_c.d~e", "a-b_c.d~e"},
		{"unicode characters", "München", "M%C3%BCnchen"},
	}
	for _, tc := range encodeOnlyCases {
		t.Run("encode only: "+tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, sanitizeValue(tc.input))
		})
	}
}

func TestNewAttributesFromEnv(t *testing.T) {
	const envName = "OTEL_RESOURCE_ATTRIBUTES"

	t.Run("env var missing returns empty map and found=false", func(t *testing.T) {
		attrs, found := NewAttributesFromEnv([]corev1.EnvVar{}, envName)
		assert.False(t, found)
		assert.Empty(t, attrs)
	})

	t.Run("empty env value returns empty map and found=true", func(t *testing.T) {
		attrs, found := NewAttributesFromEnv([]corev1.EnvVar{{Name: envName, Value: ""}}, envName)
		assert.True(t, found)
		assert.Empty(t, attrs)
	})

	t.Run("parses key=value pairs and trims whitespace", func(t *testing.T) {
		attrs, found := NewAttributesFromEnv([]corev1.EnvVar{{Name: envName, Value: " k1 = v1 , k2=v2,k3= v3  "}}, envName)
		require.True(t, found)
		require.Len(t, attrs, 3)
		assert.Equal(t, "v1", attrs["k1"])
		assert.Equal(t, "v2", attrs["k2"])
		assert.Equal(t, "v3", attrs["k3"])
	})

	t.Run("ignores malformed entries without '=' or without value", func(t *testing.T) {
		attrs, found := NewAttributesFromEnv([]corev1.EnvVar{{Name: envName, Value: "k1=v1,k2,k3=v3"}}, envName)
		require.True(t, found)
		require.Len(t, attrs, 2)
		assert.Contains(t, attrs, "k1")
		assert.Contains(t, attrs, "k3")
		assert.NotContains(t, attrs, "k2")
		assert.NotContains(t, attrs, "k4")
	})
}
