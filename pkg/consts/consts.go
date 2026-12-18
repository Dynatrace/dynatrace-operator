// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package consts

const (
	OTelCollectorNameSuffix = "-otel-collector"
	NodeCollectorNameSuffix = "-node-config-collector"

	DTComponentsSecretsRootDir = "/var/lib/dynatrace/secrets"

	HostAvailabilityDetectionEnvVar = "DT_HOST_AVAILABILITY_DETECTION"

	OTLPExporterSecretName      = "dynatrace-otlp-exporter-config"
	OTLPExporterCertsSecretName = "dynatrace-otlp-exporter-certs"

	BootstrapperInitSecretName      = "dynatrace-bootstrapper-config"
	BootstrapperInitCertsSecretName = "dynatrace-bootstrapper-certs"
	BootstrapperPullSecretName      = "dynatrace-bootstrapper-pullsecret"

	AgentInitBinDirMount = "/mnt/bin"
)
