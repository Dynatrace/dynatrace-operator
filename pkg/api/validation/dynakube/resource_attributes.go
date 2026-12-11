// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package validation

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/sanitize"
	"k8s.io/apimachinery/pkg/api/validate/content"
)

const (
	resourceAttributesLimit = 10

	// annotationNameSegmentMaxLen is the maximum length of a Kubernetes annotation name segment.
	// Resource attribute keys are used as metadata.dynatrace.com/<key>, so the sanitized key
	// must fit within this limit.
	annotationNameSegmentMaxLen = 63

	// resourceAttributeValueMaxLen is the maximum length of a resource attribute value.
	// The Dynatrace documentation defines no limit for dimension values, so the former label value limit is kept.
	resourceAttributeValueMaxLen = 63

	// minPrintableASCII and maxPrintableASCII delimit the characters allowed in resource attribute values (' ' to '~').
	minPrintableASCII = 0x20
	maxPrintableASCII = 0x7e

	warningGlobalResourceAttributesExceedsLimit   = "This resource defines %d global resource attributes, which exceeds the recommended limit of 10. Attributes increase ingestion volume resulting in higher ingest cost. Consider removing attributes or consolidating metadata before applying this DynaKube resource."
	warningOneAgentResourceAttributesExceedsLimit = "This resource defines %d resource attributes for the OneAgent, which exceeds the recommended limit of 10. Attributes increase ingestion volume resulting in higher ingest cost. Consider removing attributes or consolidating metadata before applying this DynaKube resource."
	warningOTLPResourceAttributesExceedsLimit     = "This resource defines %d resource attributes for OTLP exporter auto-configuration, which exceeds the recommended limit of 10. Attributes increase ingestion volume resulting in higher ingest cost. Consider removing attributes or consolidating metadata before applying this DynaKube resource."

	errorResourceAttributesInvalidGlobal   = "spec.resourceAttributes contains invalid entries: %s"
	errorResourceAttributesInvalidOneAgent = "spec.oneAgent.*.additionalResourceAttributes contains invalid entries: %s"
	errorResourceAttributesInvalidOTLP     = "spec.otlpExporterConfiguration.additionalResourceAttributes contains invalid entries: %s"

	warnResourceAttributesSanitizationGlobal   = "spec.resourceAttributes contains invalid keys that will be automatically renamed:%s. Consider updating these keys in your DynaKube spec to avoid confusion."
	warnResourceAttributesSanitizationOneAgent = "spec.oneAgent.*.additionalResourceAttributes contains invalid keys that will be automatically renamed:%s. Consider updating these keys in your DynaKube spec to avoid confusion."
	warnResourceAttributesSanitizationOTLP     = "spec.otlpExporterConfiguration.additionalResourceAttributes contains invalid keys that will be automatically renamed:%s. Consider updating these keys in your DynaKube spec to avoid confusion."

	errorResourceAttributesSanitizationGlobal   = "spec.resourceAttributes contains invalid keys:%s"
	errorResourceAttributesSanitizationOneAgent = "spec.oneAgent.*.additionalResourceAttributes contains invalid keys:%s"
	errorResourceAttributesSanitizationOTLP     = "spec.otlpExporterConfiguration.additionalResourceAttributes contains invalid keys:%s"
)

// validateResourceAttributeMap checks that every key is a qualified name and every value is a valid resource attribute value.
// Returns a comma-separated description of all violations, or an empty string when all entries are valid.
func validateResourceAttributeMap(attrs map[string]string) string {
	var errs []string

	for k, v := range attrs {
		if keyErrs := content.IsLabelKey(k); len(keyErrs) > 0 {
			errs = append(errs, fmt.Sprintf(", invalid key %q: %s", k, strings.Join(keyErrs, "; ")))
		}

		if valErrs := validateResourceAttributeValue(v); len(valErrs) > 0 {
			errs = append(errs, fmt.Sprintf(", invalid value %q for key %q: %s", v, k, strings.Join(valErrs, "; ")))
		}
	}

	return strings.Join(errs, "")
}

// validateResourceAttributeValue checks a resource attribute value against the rules for Dynatrace dimension values,
// further restricted so that the value can be passed on safely to all consumers:
//   - at most 63 characters,
//   - printable ASCII characters only (no control characters, no non-ASCII characters),
//   - no ',' and no '=', as these separate attributes and key/value pairs in the formats used by the consumers.
func validateResourceAttributeValue(value string) []string {
	var errs []string

	if len(value) > resourceAttributeValueMaxLen {
		errs = append(errs, fmt.Sprintf("must be no more than %d characters", resourceAttributeValueMaxLen))
	}

	var invalid []string

	for _, r := range value {
		if r == ',' || r == '=' || r < minPrintableASCII || r > maxPrintableASCII {
			if c := fmt.Sprintf("%q", r); !slices.Contains(invalid, c) {
				invalid = append(invalid, c)
			}
		}
	}

	if len(invalid) > 0 {
		errs = append(errs, fmt.Sprintf("must not contain %s (allowed are printable ASCII characters except ',' and '=')", strings.Join(invalid, " ")))
	}

	return errs
}

// checkResourceAttributeSanitization returns warning and error descriptions for keys that would
// be renamed or dropped when sanitized for use as Kubernetes annotation name segments and Dynatrace dimension keys.
// Warning: a key contains characters that will be replaced or uppercase letters that will be lowercased
// (renamed but non-empty result).
// Error: a key sanitizes to an empty string (will be dropped), two keys produce the same
// sanitized value (ambiguous collision), or the sanitized key exceeds 63 characters
// (the annotation name-segment limit for metadata.dynatrace.com/<key>).
func checkResourceAttributeSanitization(attrs map[string]string) (warns, errs string) {
	type entry struct {
		original  string
		sanitized string
	}

	entries := make([]entry, 0, len(attrs))
	for key := range attrs {
		entries = append(entries, entry{original: key, sanitized: sanitize.ResourceAttributeKey(key)})
	}

	slices.SortFunc(entries, func(a, b entry) int { return cmp.Compare(a.original, b.original) })

	var warnParts, errParts []string

	seen := map[string]string{} // sanitized → first original that produced it

	for _, e := range entries {
		if e.sanitized == "" {
			errParts = append(errParts, fmt.Sprintf(", key %q will be dropped — no valid characters remain after sanitization", e.original))

			continue
		}

		if len(e.sanitized) > annotationNameSegmentMaxLen {
			errParts = append(errParts, fmt.Sprintf(", key %q sanitizes to %q which exceeds the 63-character annotation name-segment limit", e.original, e.sanitized))

			continue
		}

		if existing, collision := seen[e.sanitized]; collision {
			errParts = append(errParts, fmt.Sprintf(", keys %q and %q both sanitize to %q — rename one to avoid an ambiguous collision", existing, e.original, e.sanitized))
		} else {
			seen[e.sanitized] = e.original
		}

		switch e.sanitized {
		case e.original:
		case strings.ToLower(e.original):
			warnParts = append(warnParts, fmt.Sprintf(", key %q will be converted to lowercase %q", e.original, e.sanitized))
		default:
			warnParts = append(warnParts, fmt.Sprintf(", key %q will be renamed to %q", e.original, e.sanitized))
		}
	}

	return strings.Join(warnParts, ""), strings.Join(errParts, "")
}

func invalidGlobalResourceAttributes(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	return formatIfNonEmpty(validateResourceAttributeMap(dk.Spec.ResourceAttributes), errorResourceAttributesInvalidGlobal)
}

func invalidOneAgentResourceAttributes(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	oa := dk.OneAgent()
	if !oa.HasAdditionalResourceAttributes() {
		return ""
	}

	return formatIfNonEmpty(validateResourceAttributeMap(oa.GetResourceAttributes()), errorResourceAttributesInvalidOneAgent)
}

func invalidOTLPResourceAttributes(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	otlpConfig := dk.OTLPExporterConfiguration()
	if !otlpConfig.HasAdditionalResourceAttributes() {
		return ""
	}

	return formatIfNonEmpty(validateResourceAttributeMap(otlpConfig.GetResourceAttributes()), errorResourceAttributesInvalidOTLP)
}

func globalResourceAttributesExceedsLimit(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	count := len(dk.Spec.ResourceAttributes)
	if count > resourceAttributesLimit {
		return fmt.Sprintf(warningGlobalResourceAttributesExceedsLimit, count)
	}

	return ""
}

func oneAgentResourceAttributesExceedsLimit(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	oa := dk.OneAgent()
	if !oa.HasAdditionalResourceAttributes() {
		return ""
	}

	count := len(oa.GetResourceAttributes())
	if count > resourceAttributesLimit {
		return fmt.Sprintf(warningOneAgentResourceAttributesExceedsLimit, count)
	}

	return ""
}

func otlpResourceAttributesExceedsLimit(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	otlpConfig := dk.OTLPExporterConfiguration()
	if !otlpConfig.HasAdditionalResourceAttributes() {
		return ""
	}

	count := len(otlpConfig.GetResourceAttributes())
	if count > resourceAttributesLimit {
		return fmt.Sprintf(warningOTLPResourceAttributesExceedsLimit, count)
	}

	return ""
}

func warnGlobalResourceAttributesSanitization(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	warns, _ := checkResourceAttributeSanitization(dk.Spec.ResourceAttributes)

	return formatIfNonEmpty(warns, warnResourceAttributesSanitizationGlobal)
}

func invalidGlobalResourceAttributesSanitization(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	_, errs := checkResourceAttributeSanitization(dk.Spec.ResourceAttributes)

	return formatIfNonEmpty(errs, errorResourceAttributesSanitizationGlobal)
}

func warnOneAgentResourceAttributesSanitization(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	oa := dk.OneAgent()
	if !oa.HasAdditionalResourceAttributes() {
		return ""
	}

	warns, _ := checkResourceAttributeSanitization(oa.GetResourceAttributes())

	return formatIfNonEmpty(warns, warnResourceAttributesSanitizationOneAgent)
}

func invalidOneAgentResourceAttributesSanitization(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	oa := dk.OneAgent()
	if !oa.HasAdditionalResourceAttributes() {
		return ""
	}

	_, errs := checkResourceAttributeSanitization(oa.GetResourceAttributes())

	return formatIfNonEmpty(errs, errorResourceAttributesSanitizationOneAgent)
}

func warnOTLPResourceAttributesSanitization(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	otlpConfig := dk.OTLPExporterConfiguration()
	if !otlpConfig.HasAdditionalResourceAttributes() {
		return ""
	}

	warns, _ := checkResourceAttributeSanitization(otlpConfig.GetResourceAttributes())

	return formatIfNonEmpty(warns, warnResourceAttributesSanitizationOTLP)
}

func invalidOTLPResourceAttributesSanitization(_ context.Context, _ *Validator, dk *dynakube.DynaKube) string {
	otlpConfig := dk.OTLPExporterConfiguration()
	if !otlpConfig.HasAdditionalResourceAttributes() {
		return ""
	}

	_, errs := checkResourceAttributeSanitization(otlpConfig.GetResourceAttributes())

	return formatIfNonEmpty(errs, errorResourceAttributesSanitizationOTLP)
}

func formatIfNonEmpty(msg, fmtStr string) string {
	if msg == "" {
		return ""
	}

	return fmt.Sprintf(fmtStr, msg)
}
