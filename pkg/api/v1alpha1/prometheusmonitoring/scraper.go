// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package prometheusmonitoring

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// ScraperNameSuffix is appended to the owning PrometheusMonitoring name to derive the base
	// name of the scraper's Kubernetes resources.
	ScraperNameSuffix = "-scraper"

	// ScraperAvailable indicates whether the scraper pool is available.
	ScraperAvailable = "ScraperAvailable"
)

// +kubebuilder:object:generate=false

// Scraper wraps the scraper Spec together with the owning PrometheusMonitoring name so
// derived state (such as Kubernetes resource names) can be computed.
type Scraper struct {
	*ScraperSpec

	namePrefix string
}

// ScraperSpec configures the scraper pool (tier 1): a Deployment of OTel Collectors
// that scrape their assigned targets and forward OTLP to the gateway pool.
type ScraperSpec struct {
	PodSpec `json:",inline"`

	// Resource requests and limits for each component pod.
	// +kubebuilder:validation:Optional
	// +kubebuilder:default={"requests":{"cpu":"1","memory":"6Gi"},"limits":{"memory":"6Gi"}}
	Resources corev1.ResourceRequirements `json:"resources,omitzero"`

	// Default interval to poll target allocator for scrape targets.
	// +kubebuilder:validation:Optional
	// +kubebuilder:default="60s"
	// +kubebuilder:validation:Format=duration
	TargetsPollInterval *metav1.Duration `json:"targetsPollInterval,omitempty"`

	// Deployment update strategy for the scraper pool.
	// +kubebuilder:validation:Optional
	Strategy appsv1.DeploymentStrategy `json:"strategy,omitzero"`
}

// NewScraper wraps the given Spec together with the owning PrometheusMonitoring name.
func NewScraper(spec *ScraperSpec, name string) *Scraper {
	return &Scraper{
		ScraperSpec: spec,
		namePrefix:  name,
	}
}

// GetDeploymentName returns the base name for the scraper's Deployment.
func (s *Scraper) GetDeploymentName() string {
	return s.namePrefix + ScraperNameSuffix
}

// GetTLSSecretName returns the name of the Secret holding the scraper's client certificate.
func (s *Scraper) GetTLSSecretName() string {
	return s.GetDeploymentName() + "-tls"
}
