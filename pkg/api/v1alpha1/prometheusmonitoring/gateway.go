// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package prometheusmonitoring

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

// GatewayNameSuffix is appended to the owning PrometheusMonitoring name to derive the base
// name of the gateway's Kubernetes resources.
const GatewayNameSuffix = "-gateway"

const GatewayAvailable = "GatewayAvailable"

// +kubebuilder:object:generate=false

// Gateway wraps the gateway Spec together with the owning PrometheusMonitoring name so
// derived state (such as Kubernetes resource names) can be computed.
type Gateway struct {
	*GatewaySpec

	namePrefix string
}

// GatewaySpec configures the gateway pool StatefulSet (tier 2): a StatefulSet of
// OTel Collectors that run stateful processors and export to Dynatrace via OTLP/HTTP.
type GatewaySpec struct {
	PodSpec `json:",inline"`

	// Resource requests and limits for each component pod.
	// +kubebuilder:validation:Optional
	// +kubebuilder:default={"requests":{"cpu":"2","memory":"8Gi"},"limits":{"memory":"8Gi"}}
	Resources corev1.ResourceRequirements `json:"resources,omitzero"`

	// StatefulSet update strategy for the gateway pool. partition: N means only
	// pods with ordinal >= N are updated; set a non-zero value for canary rollouts.
	// +kubebuilder:validation:Optional
	UpdateStrategy appsv1.StatefulSetUpdateStrategy `json:"updateStrategy,omitzero"`
}

// NewGateway wraps the given Spec together with the owning PrometheusMonitoring name.
func NewGateway(spec *GatewaySpec, name string) *Gateway {
	return &Gateway{
		GatewaySpec: spec,
		namePrefix:  name,
	}
}

// GetStatefulSetName returns the base name for the gateway's StatefulSet.
func (g *Gateway) GetStatefulSetName() string {
	return g.namePrefix + GatewayNameSuffix
}

// GetTLSSecretName returns the name of the Secret holding the gateway's server certificate.
func (g *Gateway) GetTLSSecretName() string {
	return g.GetStatefulSetName() + "-tls"
}
