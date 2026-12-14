// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package dynakube

import (
	"net"
	"strconv"

	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/sanitize"
)

const (
	selfMonitoringNameSuffix = "-self-monitoring"

	// SelfMonitoringOTLPHTTPPort is the port of the self-monitoring collector's OTLP/HTTP receiver.
	SelfMonitoringOTLPHTTPPort = 4318
)

var (
	// SelfMonitoringVolumeNames lists the volume names the operator reserves on the self-monitoring pod.
	SelfMonitoringVolumeNames = []string{consts.OTelConfigVolumeName, consts.OTelTokenVolumeName, consts.OTelCACertsVolumeName, consts.OTelTLSVolumeName}
	// SelfMonitoringVolumeMountPaths lists the mount paths the operator reserves on the self-monitoring pod.
	SelfMonitoringVolumeMountPaths = []string{consts.OTelConfigMountDir, consts.OTelTokenMountPath, consts.OTelTrustedCAMountPath, consts.OTelTLSMountPath}
)

// IsSelfMonitoringEnabled reports whether the self-monitoring collector was opted in via .spec.selfMonitoring.
func (dk *DynaKube) IsSelfMonitoringEnabled() bool {
	return dk.Spec.SelfMonitoring != nil
}

// SelfMonitoringName is the name shared by all objects that make up the self-monitoring collector.
func (dk *DynaKube) SelfMonitoringName() string {
	return dk.Name + selfMonitoringNameSuffix
}

func (s *SelfMonitoringSpec) SanitizedArgs() []string {
	return sanitize.CommandLineArgs(s.Args)
}

// SelfMonitoringTLSSecretName is the name of the Secret holding the server certificate of the self-monitoring collector.
func (dk *DynaKube) SelfMonitoringTLSSecretName() string {
	return dk.SelfMonitoringName() + "-tls"
}

// SelfMonitoringOTLPEndpoint is the base URL of the self-monitoring collector's OTLP/HTTP receiver,
// to be used by other components to export their own telemetry.
// It is HTTPS (mTLS) if the TLS mode is automatic.
func (dk *DynaKube) SelfMonitoringOTLPEndpoint() string {
	scheme := "http://"
	if dk.IsTLSAutomatic() {
		scheme = "https://"
	}

	return scheme + net.JoinHostPort(dk.SelfMonitoringName(), strconv.Itoa(SelfMonitoringOTLPHTTPPort))
}
