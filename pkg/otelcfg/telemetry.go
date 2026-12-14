// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package otelcfg

import (
	"path/filepath"

	corev1 "k8s.io/api/core/v1"
)

// TelemetryTLS are the files used by the collector's own telemetry exporter for (m)TLS, all empty means plain.
type TelemetryTLS struct {
	CAFile   string
	CertFile string
	KeyFile  string
}

// SelfMonitoring sets the collector's own telemetry config (service::telemetry) exporting
// metrics via OTLP/HTTP with delta temporality to the given base URL, e.g. "http://host:4318".
// The OTLP metrics path is appended by the SDK.
func (b *Builder) SelfMonitoring(endpoint string, tls TelemetryTLS) *Builder {
	if endpoint == "" {
		return b
	}

	exporter := map[string]any{
		"endpoint":               endpoint,
		"protocol":               "http/protobuf",
		"temporality_preference": "delta",
	}

	if tls.CAFile != "" {
		exporter["certificate"] = tls.CAFile
	}

	if tls.CertFile != "" {
		exporter["client_certificate"] = tls.CertFile
	}

	if tls.KeyFile != "" {
		exporter["client_key"] = tls.KeyFile
	}

	// https://github.com/open-telemetry/opentelemetry-collector/blob/v0.157.0/service/telemetry/otelconftelemetry/config.go#L14
	b.cfg.Service.Telemetry = map[string]any{
		"metrics": map[string]any{
			"level": "Normal",
			"readers": []any{
				map[string]any{
					"periodic": map[string]any{
						"exporter": map[string]any{
							"otlp": exporter,
						},
					},
				},
			},
		},
	}

	return b
}

// NewTelemetryTLS returns the telemetry TLS files of a mounted kubernetes.io/tls Secret that also has the caKey data key.
// The key is passed in, as the package defining it depends on this one.
func NewTelemetryTLS(dir, caKey string) TelemetryTLS {
	return TelemetryTLS{
		CAFile:   filepath.Join(dir, caKey),
		CertFile: filepath.Join(dir, corev1.TLSCertKey),
		KeyFile:  filepath.Join(dir, corev1.TLSPrivateKeyKey),
	}
}
