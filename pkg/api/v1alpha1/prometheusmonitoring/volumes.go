// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package prometheusmonitoring

import "github.com/Dynatrace/dynatrace-operator/pkg/consts"

const (
	ConfigVolumeName = "dynatrace-otel-config"
	ConfigMountDir   = "/conf"

	CACertsVolumeName  = "cacerts"
	TrustedCAMountPath = "/tls/custom/cacerts"
	TokenVolumeName    = "dt-token"
	TokenMountPath     = consts.DTComponentsSecretsRootDir + "/tokens"

	TLSVolumeName = "dynatrace-tls"
	TLSMountPath  = "/tls/auto"
)

var (
	GatewayVolumeNames      = []string{ConfigVolumeName, TokenVolumeName, CACertsVolumeName, TLSVolumeName}
	GatewayVolumeMountPaths = []string{ConfigMountDir, TokenMountPath, TrustedCAMountPath, TLSMountPath}

	ScraperVolumeNames      = []string{ConfigVolumeName, TLSVolumeName}
	ScraperVolumeMountPaths = []string{ConfigMountDir, TLSMountPath}

	SelfMonitoringVolumeNames      = []string{ConfigVolumeName, TokenVolumeName, CACertsVolumeName, TLSVolumeName}
	SelfMonitoringVolumeMountPaths = []string{ConfigMountDir, TokenMountPath, TrustedCAMountPath, TLSMountPath}

	TargetAllocatorVolumeNames      = []string{ConfigVolumeName, TLSVolumeName}
	TargetAllocatorVolumeMountPaths = []string{ConfigMountDir, TLSMountPath}
)
