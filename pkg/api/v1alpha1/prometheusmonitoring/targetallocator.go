// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package prometheusmonitoring

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// TargetAllocatorNameSuffix is appended to the owning PrometheusMonitoring name to derive
	// the base name of the Target Allocator's Kubernetes resources.
	TargetAllocatorNameSuffix = "-allocator"

	// DefaultCustomResourceSelectorLabel is the label key the Target Allocator matches
	// on Prometheus CRDs when no explicit customResourceSelector is configured.
	DefaultCustomResourceSelectorLabel = "prometheus.dynatrace.com"

	// TargetAllocatorContainerName is the name of the container running in the Target Allocator pod.
	TargetAllocatorContainerName = "targetallocator"

	// TargetAllocatorAvailable indicates whether the Target Allocator is available.
	TargetAllocatorAvailable = "TargetAllocatorAvailable"
)

// +kubebuilder:object:generate=false

// TargetAllocator wraps the Target Allocator Spec together with the owning
// PrometheusMonitoring name so derived state (such as Kubernetes resource names) can be
// computed.
type TargetAllocator struct {
	*TargetAllocatorSpec

	namePrefix string
}

// TargetAllocatorSpec configures the Target Allocator Deployment, which holds all
// Prometheus service discovery metadata and distributes scrape targets across the
// scraper pool.
type TargetAllocatorSpec struct {
	PodSpec `json:",inline"`

	// Resource requests and limits for each component pod.
	// +kubebuilder:validation:Optional
	// +kubebuilder:default={"requests":{"cpu":"10m","memory":"150Mi"},"limits":{"memory":"200Mi"}}
	Resources corev1.ResourceRequirements `json:"resources,omitzero"`

	// Default interval used by the target allocator to look for Prometheus CRs
	// (ServiceMonitor, PodMonitor, ScrapeConfig, Probe).
	// +kubebuilder:validation:Optional
	// +kubebuilder:default="60s"
	// +kubebuilder:validation:Format=duration
	ScrapeInterval *metav1.Duration `json:"scrapeInterval,omitempty"`

	// Label selector applied to all Prometheus Operator CRDs (ServiceMonitor,
	// PodMonitor, ScrapeConfig, Probe). The TA only picks up CRDs whose labels
	// match. When omitted, the operator defaults to matching
	// prometheus.dynatrace.com: "true". An empty selector {} matches all CRDs.
	// +kubebuilder:validation:Optional
	// +kubebuilder:default={"matchLabels":{"prometheus.dynatrace.com":"true"}}
	CustomResourceSelector *metav1.LabelSelector `json:"customResourceSelector,omitempty"`

	// Restricts which namespaces the TA watches for CRDs. An empty selector {}
	// matches all namespaces.
	// +kubebuilder:validation:Optional
	CustomResourceNamespaceSelector *metav1.LabelSelector `json:"customResourceNamespaceSelector,omitempty"`

	// DenyFSAccessThroughSMs causes the Target Allocator to drop ServiceMonitor and
	// PodMonitor endpoints that reference arbitrary files on the file system. When
	// enabled, endpoints with bearerTokenFile, tlsConfig.caFile, tlsConfig.certFile,
	// or tlsConfig.keyFile are dropped from the produced scrape configuration while
	// the remaining endpoints are kept. This prevents tenants from stealing the
	// Collector's service account token via ServiceMonitor bearerTokenFile
	// references. This is the equivalent of ArbitraryFSAccessThroughSMs.Deny from
	// the Prometheus Operator.
	// Defaults to true. Prefer Secret and ConfigMap references instead of files.
	// +kubebuilder:validation:Optional
	// +kubebuilder:default=true
	DenyFSAccessThroughSMs *bool `json:"denyFSAccessThroughSMs,omitempty"`

	// Deployment update strategy for the Target Allocator.
	// +kubebuilder:validation:Optional
	Strategy appsv1.DeploymentStrategy `json:"strategy,omitzero"`
}

// NewTargetAllocator wraps the given Spec together with the owning PrometheusMonitoring name.
func NewTargetAllocator(spec *TargetAllocatorSpec, name string) *TargetAllocator {
	return &TargetAllocator{
		TargetAllocatorSpec: spec,
		namePrefix:          name,
	}
}

// GetDeploymentName returns the base name for the Target Allocator's Deployment.
func (ta *TargetAllocator) GetDeploymentName() string {
	return ta.namePrefix + TargetAllocatorNameSuffix
}

// GetTLSSecretName returns the name of the Secret holding the Target Allocator's server certificate.
func (ta *TargetAllocator) GetTLSSecretName() string {
	return ta.GetDeploymentName() + "-tls"
}

// IsFSAccessDenied returns whether Prometheus monitors are denied access to the scraper's
// file system. Defaults to true when unset.
func (spec *TargetAllocatorSpec) IsFSAccessDenied() bool {
	return spec.DenyFSAccessThroughSMs == nil || *spec.DenyFSAccessThroughSMs
}
