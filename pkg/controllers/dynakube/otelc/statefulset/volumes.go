// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package statefulset

import (
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/otelc/configuration"
	otelcconsts "github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/otelc/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

const (
	// Volume names and paths
	caCertsVolumeName = "cacerts"
	agCertVolumeName  = "agcert"

	customTLSCertVolumeName            = "telemetry-ingest-custom-tls"
	telemetryCollectorConfigVolumeName = "telemetry-collector-config"
	telemetryCollectorConfigPath       = "/config"
)

func setVolumes(dk *dynakube.DynaKube) func(o *appsv1.StatefulSet) {
	var volumes []corev1.Volume

	mode := new(int32(0o640))

	if isTrustedCAsVolumeNeeded(dk) {
		volumes = append(volumes, corev1.Volume{
			Name: caCertsVolumeName,
			ConfigMap: &corev1.ConfigMapVolumeSource{
				Name: dk.Spec.TrustedCAs,
				Items: []corev1.KeyToPath{
					{
						Key:  dynakube.TrustedCAKey,
						Path: tls.TrustedCAsFileName,
					},
				},
			},
		})
	}

	if dk.IsAGCertificateNeeded() {
		volumes = append(volumes, corev1.Volume{
			Name: agCertVolumeName,
			Secret: &corev1.SecretVolumeSource{
				SecretName: dk.ActiveGate().GetTLSSecretName(),
				Items: []corev1.KeyToPath{
					{
						Key:  dynakube.TLSServerCrtDataName,
						Path: otelcconsts.ActiveGateCertFile,
					},
				},
				DefaultMode: mode,
			},
		})
	}

	if dk.TelemetryIngest().TLSRefName != "" {
		volumes = append(volumes, corev1.Volume{
			Name: customTLSCertVolumeName,
			Secret: &corev1.SecretVolumeSource{
				SecretName: dk.TelemetryIngest().TLSRefName,
				Items: []corev1.KeyToPath{
					{
						Key:  corev1.TLSCertKey,
						Path: corev1.TLSCertKey,
					},
					{
						Key:  corev1.TLSPrivateKeyKey,
						Path: corev1.TLSPrivateKeyKey,
					},
				},
				DefaultMode: mode,
			},
		})
	}

	volumes = append(volumes, corev1.Volume{
		Name: telemetryCollectorConfigVolumeName,
		ConfigMap: &corev1.ConfigMapVolumeSource{
			Name: configuration.GetConfigMapName(dk.Name),
		},
	})

	return func(o *appsv1.StatefulSet) {
		o.Spec.Template.Spec.Volumes = volumes
	}
}

func buildContainerVolumeMounts(dk *dynakube.DynaKube) []corev1.VolumeMount {
	var vm []corev1.VolumeMount

	if isTrustedCAsVolumeNeeded(dk) {
		vm = append(vm, corev1.VolumeMount{
			Name:      caCertsVolumeName,
			MountPath: otelcconsts.TrustedCAVolumeMountPath,
			ReadOnly:  true,
		})
	}

	if dk.IsAGCertificateNeeded() {
		vm = append(vm, corev1.VolumeMount{
			Name:      agCertVolumeName,
			MountPath: otelcconsts.ActiveGateTLSCertCAVolumeMountPath,
			ReadOnly:  true,
		})
	}

	if dk.TelemetryIngest().TLSRefName != "" {
		vm = append(vm, corev1.VolumeMount{
			Name:      customTLSCertVolumeName,
			MountPath: otelcconsts.CustomTLSCertMountPath,
			ReadOnly:  true,
		})
	}

	vm = append(vm, corev1.VolumeMount{
		Name:      telemetryCollectorConfigVolumeName,
		MountPath: telemetryCollectorConfigPath,
		ReadOnly:  true,
	})

	return vm
}

func isTrustedCAsVolumeNeeded(dk *dynakube.DynaKube) bool {
	return dk.IsCACertificateNeeded()
}
