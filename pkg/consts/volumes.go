// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package consts

// Volumes and mount paths shared by the OTel collector based pods (PrometheusMonitoring and DynaKube self-monitoring).
const (
	OTelConfigVolumeName = "dynatrace-otel-config"
	OTelConfigMountDir   = "/conf"

	OTelCACertsVolumeName  = "cacerts"
	OTelTrustedCAMountPath = "/tls/custom/cacerts"
	OTelTokenVolumeName    = "dt-token"
	OTelTokenMountPath     = DTComponentsSecretsRootDir + "/tokens"

	OTelTLSVolumeName = "dynatrace-tls"
	OTelTLSMountPath  = "/tls/auto"
)
