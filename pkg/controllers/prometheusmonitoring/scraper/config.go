// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package scraper

import (
	"path/filepath"

	operatortls "github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"
	"github.com/Dynatrace/dynatrace-operator/pkg/otelcfg"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pipeline"
	corev1 "k8s.io/api/core/v1"
)

// Component and pipeline IDs are typed constants so that MustNewID validates the names
// at program start, and the string representations derive from a single source.
var (
	prometheusID    = component.MustNewID("prometheus")
	loadBalancingID = component.MustNewID("load_balancing")
)

// scraperConfigData holds the inputs to the scraper's OTel Collector config that are
// derived from the owning PrometheusMonitoring.
type scraperConfigData struct {
	// TargetAllocatorEndpoint is the URL the Prometheus receiver polls for its share
	// of the scrape targets.
	TargetAllocatorEndpoint string

	// GatewayService is the "<name>.<namespace>" service reference passed to the
	// load-balancing exporter's k8s resolver. It must not include the FQDN suffix
	// or port — those are expressed separately in the exporter config.
	GatewayService string

	// TargetsPollInterval is how often the receiver re-polls the target allocator.
	TargetsPollInterval string

	// SelfMonitoringEndpoint is the OTLP/HTTP base URL the collector exports its own metrics to. Empty disables it.
	SelfMonitoringEndpoint string
	SelfMonitoringTLS      otelcfg.TelemetryTLS

	// TLSDir holds the client certificate and the CA for mTLS to the target allocator and the gateway. Empty disables TLS.
	TLSDir string
}

func buildClientTLS(dir string) map[string]any {
	return map[string]any{
		"ca_file":   filepath.Join(dir, operatortls.CACertKey),
		"cert_file": filepath.Join(dir, corev1.TLSCertKey),
		"key_file":  filepath.Join(dir, corev1.TLSPrivateKeyKey),
	}
}

func buildConfig(data scraperConfigData) *otelcfg.Config {
	return otelcfg.NewBuilder().
		Receiver(prometheusID, buildPrometheusReceiver(data)).
		MemoryLimiter(otelcfg.PrometheusMonitoringMemoryLimiter).
		Exporter(loadBalancingID, buildLoadBalancingExporter(data)).
		HealthCheck().
		SelfMonitoring(data.SelfMonitoringEndpoint, data.SelfMonitoringTLS).
		Build(pipeline.SignalMetrics)
}

func buildLoadBalancingExporter(data scraperConfigData) component.Config {
	tls := map[string]any{"insecure": true}
	if data.TLSDir != "" {
		tls = buildClientTLS(data.TLSDir)
		// The resolver dials the gateway pods by IP, the certificate is issued for the Service.
		tls["server_name_override"] = data.GatewayService
	}

	return map[string]any{
		"protocol": map[string]any{
			"otlp": map[string]any{"tls": tls},
		},
		"resolver": map[string]any{
			"k8s": map[string]any{
				"service": data.GatewayService,
				"ports":   []int{otelcfg.OTLPReceiverGRPCPort},
			},
		},
		"retry_on_failure": map[string]any{
			"enabled":          true,
			"initial_interval": "5s",
			"max_interval":     "30s",
			"max_elapsed_time": "300s",
		},
		"routing_key": "resource",
		"sending_queue": map[string]any{
			"batch": map[string]any{
				"flush_timeout": "10s",
				"max_size":      5000,
				"min_size":      500,
			},
			"enabled":       true,
			"num_consumers": 10,
			"queue_size":    10000,
		},
		"timeout": "10s",
	}
}

// buildPrometheusReceiver configures the Prometheus receiver in target-allocator mode:
// scrape targets are not listed statically but fetched from the target allocator, which
// assigns each scraper its share. collector_id identifies this pod in that assignment,
// so it must be unique and stable per pod.
func buildPrometheusReceiver(data scraperConfigData) component.Config {
	targetAllocator := map[string]any{
		"endpoint":     data.TargetAllocatorEndpoint,
		"interval":     data.TargetsPollInterval,
		"collector_id": "${env:MY_POD_NAME}",
	}

	// Used for the scrape configs and the targets: the target allocator serves resolved secrets only over mTLS.
	if data.TLSDir != "" {
		targetAllocator["tls"] = buildClientTLS(data.TLSDir)
	}

	return map[string]any{"target_allocator": targetAllocator}
}
