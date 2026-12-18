// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package prometheusmonitoring

import "github.com/Dynatrace/dynatrace-operator/pkg/consts"

var (
	GatewayVolumeNames      = []string{consts.OTelConfigVolumeName, consts.OTelTokenVolumeName, consts.OTelCACertsVolumeName, consts.OTelTLSVolumeName}
	GatewayVolumeMountPaths = []string{consts.OTelConfigMountDir, consts.OTelTokenMountPath, consts.OTelTrustedCAMountPath, consts.OTelTLSMountPath}

	ScraperVolumeNames      = []string{consts.OTelConfigVolumeName, consts.OTelTLSVolumeName}
	ScraperVolumeMountPaths = []string{consts.OTelConfigMountDir, consts.OTelTLSMountPath}

	TargetAllocatorVolumeNames      = []string{consts.OTelConfigVolumeName, consts.OTelTLSVolumeName}
	TargetAllocatorVolumeMountPaths = []string{consts.OTelConfigMountDir, consts.OTelTLSMountPath}
)
