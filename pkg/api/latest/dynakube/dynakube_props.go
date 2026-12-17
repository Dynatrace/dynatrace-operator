// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package dynakube

import (
	"net/url"
	"os"
	"slices"
	"time"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/conversion"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/status"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/dtapiurl"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

const (
	// MaxNameLength is the maximum length of a DynaKube's name, we tend to add suffixes to the name to avoid name collisions for resources related to the DynaKube. (example: dkName-activegate-<some-hash>)
	// The limit is necessary because kubernetes uses the name of some resources (ActiveGate StatefulSet) for the label value, which has a limit of 63 characters. (see https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/#syntax-and-character-set)
	MaxNameLength = 40

	PullSecretSuffix = "-pull-secret"

	DefaultMinRequestThresholdMinutes = 15
)

func (dk *DynaKube) FF() *exp.FeatureFlags {
	return exp.NewFlags(dk.Annotations, ptr.Deref(dk.Status.APIToken.Platform, false))
}

func (dk *DynaKube) HasPlatformToken() bool {
	return ptr.Deref(dk.Status.APIToken.Platform, false)
}

func (dk *DynaKube) RemovedFields() *conversion.RemovedFields {
	if dk.Annotations == nil {
		// Set this value here instead of in the conversion package to prevent having to use a pointer to map.
		// Pointer to map is the only way to initialize a nil map function argument.
		dk.Annotations = make(map[string]string)
	}

	return conversion.NewRemovedFields(dk.Annotations)
}

// APIURL returns the API URL that the operator and its components should communicate with.
//
// The returned value is normalized to its 2nd gen equivalent: a 3rd gen URL (*.apps.*) is
// remapped to its 2nd gen form, while a 2nd gen URL is returned unchanged. This is required
// because the Environment V2 API (ingest, settings, tenant registry, ...) is only served on
// 2nd gen URLs. Use dk.Spec.APIURL directly when the raw, user-provided value is needed
// (e.g. validation).
func (dk *DynaKube) APIURL() string {
	return dtapiurl.ToSecondGen(dk.Spec.APIURL)
}

// NetworkZone returns the network zone that is actually in use: the user-managed spec.networkZone if set,
// otherwise the ID of the spec.operatorManagedNetworkZone. It is empty if neither is set.
func (dk *DynaKube) NetworkZone() string {
	if dk.Spec.NetworkZone != "" {
		return dk.Spec.NetworkZone
	}

	if dk.Spec.OperatorManagedNetworkZone != nil {
		return dk.Spec.OperatorManagedNetworkZone.ID
	}

	return ""
}

func (dk *DynaKube) Conditions() *[]metav1.Condition { return &dk.Status.Conditions }

// APIURLHost returns the host of the raw dk.Spec.APIURL.
// E.g. if the APIURL is set to "https://my-tenant.dynatrace.com/api", it returns "my-tenant.dynatrace.com"
// If the URL cannot be parsed, it returns an empty string.
//
// Unlike APIURL(), this intentionally uses the raw, un-normalized value: it is used to derive
// the tenant image registry host, which is only available on 2nd gen URLs. A 3rd gen URL
// (*.apps.*) therefore yields a non-functional registry host on purpose, instead of silently
// pointing at a 2nd gen host that does not serve a registry for that tenant either.
func (dk *DynaKube) APIURLHost() string {
	parsedURL, err := url.Parse(dk.Spec.APIURL)
	if err != nil {
		return ""
	}

	return parsedURL.Host
}

// PullSecretName returns the name of the pull secret to be used for immutable images.
func (dk *DynaKube) PullSecretName() string {
	if dk.Spec.CustomPullSecret != "" {
		return dk.Spec.CustomPullSecret
	}

	return dk.TenantRegistryPullSecretName()
}

func (dk *DynaKube) TenantRegistryPullSecretName() string {
	return dk.Name + PullSecretSuffix
}

func (dk *DynaKube) PullSecretNames() []string {
	var names []string

	if !ptr.Deref(dk.Status.APIToken.Platform, false) {
		names = append(names, dk.TenantRegistryPullSecretName())
	}

	return append(names, dk.customPullSecretNames()...)
}

func (dk *DynaKube) customPullSecretNames() []string {
	var names []string

	if dk.Spec.CustomPullSecret != "" {
		names = append(names, dk.Spec.CustomPullSecret)
	}

	if helmPullSecret := os.Getenv(k8senv.DTOperatorPullSecretEnvName); helmPullSecret != "" && !slices.Contains(names, helmPullSecret) {
		names = append(names, helmPullSecret)
	}

	return names
}

func (dk *DynaKube) TenantRegistryPullSecretReferences() []corev1.LocalObjectReference {
	return []corev1.LocalObjectReference{
		{Name: dk.TenantRegistryPullSecretName()},
	}
}

func (dk *DynaKube) CustomPullSecretReferences() []corev1.LocalObjectReference {
	names := dk.customPullSecretNames()
	if len(names) == 0 {
		return nil
	}

	refs := make([]corev1.LocalObjectReference, len(names))

	for i, name := range names {
		refs[i].Name = name
	}

	return refs
}

func (dk *DynaKube) ImagePullSecretReferences() []corev1.LocalObjectReference {
	var refs []corev1.LocalObjectReference

	if !dk.FF().IsPublicRegistry() {
		refs = append(refs, dk.TenantRegistryPullSecretReferences()...)
	}

	return append(refs, dk.CustomPullSecretReferences()...)
}

// Tokens returns the name of the Secret to be used for tokens.
func (dk *DynaKube) Tokens() string {
	if tkns := dk.Spec.Tokens; tkns != "" {
		return tkns
	}

	return dk.Name
}

func (dk *DynaKube) TenantUUID() (string, error) {
	switch {
	case dk.Status.OneAgent.ConnectionInfo.TenantUUID != "":
		return dk.Status.OneAgent.ConnectionInfo.TenantUUID, nil
	case dk.Status.ActiveGate.ConnectionInfo.TenantUUID != "":
		return dk.Status.ActiveGate.ConnectionInfo.TenantUUID, nil
	case dk.Status.KubernetesMonitoring.ConnectionInfo.TenantUUID != "":
		return dk.Status.KubernetesMonitoring.ConnectionInfo.TenantUUID, nil
	default:
		return "", errors.New("tenant UUID not available")
	}
}

func (dk *DynaKube) GetDynatraceAPIRequestThreshold() uint16 {
	if dk.Spec.DynatraceAPIRequestThreshold == nil {
		return DefaultMinRequestThresholdMinutes
	}

	return *dk.Spec.DynatraceAPIRequestThreshold
}

func (dk *DynaKube) APIRequestThreshold() time.Duration {
	return time.Duration(dk.GetDynatraceAPIRequestThreshold()) * time.Minute
}

func (dk *DynaKube) IsCodeModulesStatusReady() bool {
	if dk.OneAgent().GetCustomCodeModulesImage() != "" || dk.FF().IsPublicRegistry() {
		if dk.OneAgent().GetCodeModulesImage() == "" {
			return false
		}
	} else if dk.OneAgent().GetCodeModulesVersion() == "" || dk.OneAgent().GetCodeModulesVersion() == string(status.CustomImageVersionSource) {
		return false
	}

	return true
}

func (dk *DynaKube) GetResourceAttributes() map[string]string {
	return dk.Spec.ResourceAttributes
}

func (dk *DynaKube) PublicRegistryOverride() string {
	return dk.Spec.PublicRegistryOverride
}

func (dk *DynaKube) OTelCollectorStatefulsetName() string {
	return dk.Name + consts.OTelCollectorNameSuffix
}

func (dk *DynaKube) IsAGCertificateNeeded() bool {
	if dk.ActiveGate().IsEnabled() && dk.ActiveGate().HasCaCert() {
		return true
	}

	return false
}

func (dk *DynaKube) IsCACertificateNeeded() bool {
	if !dk.ActiveGate().IsEnabled() && dk.Spec.TrustedCAs != "" {
		return true
	}

	return false
}

// TLSMode returns the effective TLS mode for in-cluster Operand traffic.
func (dk *DynaKube) TLSMode() TLSMode {
	if string(dk.Spec.TLS.Mode) == "" {
		return TLSModeAutomatic
	}

	return dk.Spec.TLS.Mode
}

func (dk *DynaKube) IsTLSAutomatic() bool {
	return dk.TLSMode() == TLSModeAutomatic
}

func (dk *DynaKube) IsTLSOff() bool {
	return dk.TLSMode() == TLSModeOff
}
