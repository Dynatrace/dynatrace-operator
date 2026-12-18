// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package attributes

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

// toResultMap converts the slice of "key=value" strings produced by Convert into a map.
func toResultMap(pairs []string) map[string]string {
	m := make(map[string]string, len(pairs))
	for _, p := range pairs {
		k, v, _ := strings.Cut(p, "=")
		m[k] = v
	}

	return m
}

// simpleConvertFunc formats each attribute as "key=value".
func simpleConvertFunc(k, v string) string { return k + "=" + v }

func TestSetCustomAttributes(t *testing.T) {
	t.Run("bulk copies all entries into custom", func(t *testing.T) {
		attrs := newPodAttrs()
		attrs.SetCustomAttributes(map[string]string{"a": "1", "b": "2"})
		assert.Equal(t, "1", attrs.custom["a"])
		assert.Equal(t, "2", attrs.custom["b"])
	})
}

func TestGetPodEnvVars(t *testing.T) {
	t.Run("returns the internal podEnvVars slice", func(t *testing.T) {
		attrs := newPodAttrs()
		env := corev1.EnvVar{Name: "FOO", Value: "bar"}
		attrs.podEnvVars = append(attrs.podEnvVars, env)
		result := attrs.GetPodEnvVars()
		require.Len(t, result, 1)
		assert.Equal(t, env, result[0])
	})

	t.Run("returns empty slice when no env vars set", func(t *testing.T) {
		attrs := newPodAttrs()
		assert.Empty(t, attrs.GetPodEnvVars())
	})
}

func TestConvert_Method(t *testing.T) {
	t.Run("combines and converts attributes to key=value strings", func(t *testing.T) {
		attrs := newPodAttrs()
		attrs.workloadInfo["k8s.workload.kind"] = "deployment"
		attrs.custom["my.attr"] = "custom-val"

		result := attrs.Convert(simpleConvertFunc)

		m := toResultMap(result)
		assert.Equal(t, "deployment", m["k8s.workload.kind"])
		assert.Equal(t, "custom-val", m["my.attr"])
	})

	t.Run("passes ContainerAttributes into the result", func(t *testing.T) {
		attrs := newPodAttrs()
		container := Container{ContainerName: "my-container"}

		result := attrs.Convert(simpleConvertFunc, container)

		m := toResultMap(result)
		assert.Equal(t, "my-container", m[K8sContainerNameAttr])
	})
}

func TestConvertWithEncodedValues(t *testing.T) {
	encode := func(v string) string { return "enc(" + v + ")" }

	newAttrs := func() *Pod {
		attrs := newPodAttrs()
		attrs.workloadInfo["k8s.workload.kind"] = "deployment"
		attrs.rules["rule.attr"] = "rule"
		attrs.dynakube["dk.attr"] = "dk"
		attrs.dynakube["collision"] = "from-dynakube"
		attrs.namespaceAnnotations["ns.attr"] = "ns"
		attrs.workloadAnnotations["workload.attr"] = "workload"
		attrs.podAnnotations["pod.attr"] = "pod"
		attrs.deprecated["dt.kubernetes.workload.kind"] = "deployment"
		attrs.custom["custom.attr"] = "a%20b"
		attrs.custom["collision"] = "from-env"

		return attrs
	}

	t.Run("encodes all values except the custom ones", func(t *testing.T) {
		result := toResultMap(newAttrs().ConvertWithEncodedValues(encode, simpleConvertFunc, Container{ContainerName: "app"}))

		assert.Equal(t, map[string]string{
			"k8s.workload.kind":  "enc(deployment)",
			K8sContainerNameAttr: "enc(app)",
			"rule.attr":          "enc(rule)",
			"dk.attr":            "enc(dk)",
			"ns.attr":            "enc(ns)",
			"workload.attr":      "enc(workload)",
			"pod.attr":           "enc(pod)",
			"custom.attr":        "a%20b",
			"collision":          "from-env",
		}, result)
	})

	t.Run("includes encoded deprecated attributes if enabled", func(t *testing.T) {
		attrs := newAttrs()
		attrs.useDeprecated = true

		result := toResultMap(attrs.ConvertWithEncodedValues(encode, simpleConvertFunc))

		assert.Equal(t, "enc(deployment)", result["dt.kubernetes.workload.kind"])
		assert.Equal(t, "from-env", result["collision"])
	})

	t.Run("does not modify the stored attributes", func(t *testing.T) {
		attrs := newAttrs()
		attrs.ConvertWithEncodedValues(encode, simpleConvertFunc)

		assert.Equal(t, "dk", attrs.dynakube["dk.attr"])
		assert.Equal(t, "a%20b", attrs.custom["custom.attr"])
	})
}

func TestSetDynakubeAttributes(t *testing.T) {
	attrs := newPodAttrs()
	attrs.SetDynakubeAttributes(t.Context(), map[string]string{"My.Key": "Value", "foo/bar": "v", "///": "dropped"})

	assert.Equal(t, map[string]string{"My.Key": "Value", "foo_bar": "v"}, attrs.dynakube)
}

func TestConvert(t *testing.T) {
	t.Run("applies convertFunc to each entry and returns all results", func(t *testing.T) {
		attrs := map[string]string{
			"key1": "val1",
			"key2": "val2",
		}
		result := convert(attrs, func(k, v string) string { return k + "=" + v })
		assert.ElementsMatch(t, []string{"key1=val1", "key2=val2"}, result)
	})

	t.Run("empty map returns empty slice", func(t *testing.T) {
		result := convert(map[string]string{}, func(k, v string) string { return k + "=" + v })
		assert.Empty(t, result)
	})

	t.Run("convertFunc receives both key and value", func(t *testing.T) {
		attrs := map[string]string{"mykey": "myval"}
		var gotKey, gotVal string
		convert(attrs, func(k, v string) string {
			gotKey, gotVal = k, v

			return ""
		})
		assert.Equal(t, "mykey", gotKey)
		assert.Equal(t, "myval", gotVal)
	})

	// Regression: convert() must not include empty strings returned by the convertFunc.
	// If it did, strings.Join(result, ",") would produce spurious commas in
	// OTEL_RESOURCE_ATTRIBUTES (e.g. "k1=v1,,k2=v2") for attributes with empty values
	// such as dt.entity.kubernetes_cluster when KubernetesClusterMEID is not yet set.
	t.Run("empty return values from convertFunc are excluded", func(t *testing.T) {
		attrs := map[string]string{
			"key-with-value": "val",
			"key-empty":      "",
		}
		result := convert(attrs, func(k, v string) string {
			if v == "" {
				return ""
			}

			return k + "=" + v
		})
		assert.Equal(t, []string{"key-with-value=val"}, result)
	})
}
