// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package resourceattributes

import (
	"net/url"
	"slices"
	"strings"

	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	"github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/attributes"
	corev1 "k8s.io/api/core/v1"
)

type Attributes map[string]string

func NewAttributesFromEnv(envs []corev1.EnvVar, name string) (map[string]string, bool) {
	res := make(map[string]string)
	found := false

	if ev := k8senv.Find(envs, name); ev != nil {
		found = true

		for pair := range strings.SplitSeq(ev.Value, ",") {
			if key, value, ok := strings.Cut(pair, "="); ok {
				res[strings.TrimSpace(key)] = strings.TrimSpace(value)
			}
		}
	}

	return res, found
}

// sanitizeValue percent-encodes value for use in OTEL_RESOURCE_ATTRIBUTES, except for the
// small set of operator-injected env refs that the kubelet must expand at pod startup.
// The value is raw text and is only encoded, never decoded: a literal "%41" is written as
// "%2541", which the SDK decodes back to "%41".
// The OTel spec uses percent-encoding (W3C Baggage style), where '+' is a literal character,
// so a space must be written as "%20". url.QueryEscape writes a space as '+' and a literal '+'
// as "%2B", so every '+' in its output is a space. '$' stays encoded, so the kubelet does not
// expand "$(VAR)" references (url.PathEscape would leave '$' raw).
// See https://opentelemetry.io/docs/specs/otel/resource/sdk/#specifying-resource-information-via-an-environment-variable
func sanitizeValue(value string) string {
	if slices.Contains(attributes.SafeEnvRefs, value) {
		return value
	}

	return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}
