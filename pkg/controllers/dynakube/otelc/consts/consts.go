// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package consts

import "github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"

const (
	OTLPAPIEndpointConfigMapName = "dynatrace-otlp-api-endpoint"

	ConfigFieldName                   = "telemetry.yaml"
	TelemetryCollectorConfigmapSuffix = "-telemetry-collector-config"

	CustomTLSCertMountPath = "/tls/custom/telemetry"

	TrustedCAVolumeMountPath = "/tls/custom/cacerts"
	TrustedCAVolumePath      = TrustedCAVolumeMountPath + "/" + tls.TrustedCAsFileName

	ActiveGateCertFile                 = "cert.pem"
	ActiveGateTLSCertCAVolumeMountPath = "/tls/custom/activegate"
	ActiveGateTLSCertVolumePath        = ActiveGateTLSCertCAVolumeMountPath + "/" + ActiveGateCertFile

	EnvDataIngestToken = "DT_DATA_INGEST_TOKEN"
)
