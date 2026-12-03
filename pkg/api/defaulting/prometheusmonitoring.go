// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package defaulting

import (
	"context"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

// Default resources of the PrometheusMonitoring components, taken from the Dynatrace
// resource sizing reference (tier1-scraper, tier2-gateway and allocator values files).
// Without a memory limit the collectors' memory_limiter processor can't protect the pod,
// and pods without requests run as BestEffort.
var (
	scraperResources   = newResources("1", "6Gi", "6Gi")
	gatewayResources   = newResources("2", "8Gi", "8Gi")
	allocatorResources = newResources("10m", "150Mi", "200Mi")
)

func newResources(cpuRequest, memoryRequest, memoryLimit string) corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse(cpuRequest),
			corev1.ResourceMemory: resource.MustParse(memoryRequest),
		},
		Limits: corev1.ResourceList{
			corev1.ResourceMemory: resource.MustParse(memoryLimit),
		},
	}
}

type pmDefaulter struct{}

var _ admission.Defaulter[*prometheusmonitoring.PrometheusMonitoring] = &pmDefaulter{}

// Default applies all defaulting rules to the PrometheusMonitoring.
func (d *pmDefaulter) Default(ctx context.Context, pm *prometheusmonitoring.PrometheusMonitoring) error {
	d.defaultResources(ctx, pm)

	return nil
}

// defaultResources sets the default resources of the scraper, gateway and target allocator,
// if the user didn't configure any requests or limits for the component.
func (d *pmDefaulter) defaultResources(ctx context.Context, pm *prometheusmonitoring.PrometheusMonitoring) {
	_, log := logd.NewFromContext(ctx, "prometheusmonitoring-defaulting")

	components := []struct {
		name      string
		resources *corev1.ResourceRequirements
		defaults  corev1.ResourceRequirements
	}{
		{"scraper", &pm.Spec.Scraper.Resources, scraperResources},
		{"gateway", &pm.Spec.Gateway.Resources, gatewayResources},
		{"targetAllocator", &pm.Spec.TargetAllocator.Resources, allocatorResources},
	}

	for _, c := range components {
		if len(c.resources.Requests) != 0 || len(c.resources.Limits) != 0 {
			continue
		}

		*c.resources = *c.defaults.DeepCopy()

		log.Info("defaulted resources", "component", c.name)
	}
}
