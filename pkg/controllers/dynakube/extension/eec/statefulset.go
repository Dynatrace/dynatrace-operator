// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package eec

import (
	"context"
	"maps"
	"strconv"

	"github.com/Dynatrace/dynatrace-operator/pkg/api"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/activegate/capability"
	eecConsts "github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/extension/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/hasher"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8saffinity"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sconditions"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8slabel"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8ssecuritycontext"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8stopology"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8ssecret"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8sstatefulset"
	"github.com/pkg/errors"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

const (
	containerName      = "extension-controller"
	serviceAccountName = "dynatrace-extension-controller"

	// Env variable names
	envTenantID                     = "TenantId"
	envServerURL                    = "ServerUrl"
	envEECTokenPath                 = "EecTokenPath"
	envEECIngestPort                = "EecIngestPort"
	envExtensionsModuleExecPathName = "ExtensionsModuleExecPath"
	envDsInstallDirName             = "DsInstallDir"
	envK8sClusterID                 = "K8sClusterUID"
	envK8sClusterName               = "K8sClusterName"
	envActiveGateTrustedCertName    = "ActiveGateTrustedCert"
	envK8sExtServiceURL             = "K8sExtServiceUrl"
	envHTTPSCertPathPem             = "DsHttpsCertPathPem"
	envHTTPSPrivKeyPathPem          = "DsHttpsPrivKeyPathPem"
	envDSTokenPath                  = "DSTokenPath"
	envRuntimeConfigMountPath       = "RuntimeConfigMountPath"
	envCustomCertificateMountPath   = "ExtensionCustomCertificateMountPath"
	// Env variable values
	envExtensionsModuleExecPath = "/opt/dynatrace/remotepluginmodule/agent/lib64/extensionsmodule"
	envDsInstallDir             = "/opt/dynatrace/remotepluginmodule/agent/datasources"
	envActiveGateTrustedCert    = activeGateTrustedCertMountPath + "/" + dynakube.TLSServerCrtDataName
	envEECHTTPSCertPathPem      = httpsCertMountPath + "/" + corev1.TLSCertKey
	envEECHTTPSPrivKeyPathPem   = httpsCertMountPath + "/" + corev1.TLSPrivateKeyKey
	// Volume names and paths
	eecTokenMountPath               = "/secrets/tokens"
	customCertificateMountPath      = "/secrets/extensions"
	customCertificateVolumeName     = "extension-custom-certs"
	runtimeVolumeName               = "agent-runtime"
	runtimeMountPath                = "/var/lib/dynatrace/remotepluginmodule"
	customConfigVolumeName          = "custom-config"
	customConfigMountPath           = "/secrets/config"
	activeGateTrustedCertVolumeName = "server-certs"
	activeGateTrustedCertMountPath  = "/secrets/ag"
	httpsCertVolumeName             = "https-certs"
	httpsCertMountPath              = "/secrets/https"
	runtimeConfigurationFilename    = "runtimeConfiguration"
	serviceURLScheme                = "https://"

	legacyConfigurationVolumeName = "runtime-configuration"
	legacyConfigurationMountPath  = "/var/lib/dynatrace/remotepluginmodule/agent/conf"
	legacyRuntimeMountPath        = "/var/lib/dynatrace/remotepluginmodule/agent/runtime"
	legacyLogVolumeName           = "log"
	legacyLogMountPath            = "/var/lib/dynatrace/remotepluginmodule/log"

	userGroupID int64 = 1001
)

func useLegacyMounts(dk *dynakube.DynaKube) bool {
	return exp.NewFlags(dk.Annotations, false).UseEECLegacyMounts()
}

func (r *Reconciler) createOrUpdateStatefulset(ctx context.Context, dk *dynakube.DynaKube, imageURI string) error {
	log := logd.FromContext(ctx)

	appLabels := buildAppLabels(dk)

	templateAnnotations, err := r.buildTemplateAnnotations(ctx, dk)
	if err != nil {
		return err
	}

	topologySpreadConstraints := k8stopology.MaxOnePerNode(appLabels)
	if len(dk.Spec.Templates.ExtensionExecutionController.TopologySpreadConstraints) > 0 {
		topologySpreadConstraints = dk.Spec.Templates.ExtensionExecutionController.TopologySpreadConstraints
	}

	desiredSts, err := k8sstatefulset.Build(dk, dk.Extensions().GetExecutionControllerStatefulsetName(), buildContainer(dk, imageURI),
		k8sstatefulset.SetReplicas(1),
		k8sstatefulset.SetPodManagementPolicy(appsv1.ParallelPodManagement),
		k8sstatefulset.SetAllLabels(appLabels.BuildLabels(), appLabels.BuildMatchLabels(), appLabels.BuildLabels(), dk.Spec.Templates.ExtensionExecutionController.Labels),
		k8sstatefulset.SetAllAnnotations(nil, templateAnnotations),
		k8sstatefulset.SetAffinity(buildAffinity()),
		k8sstatefulset.SetTolerations(dk.Spec.Templates.ExtensionExecutionController.Tolerations),
		k8sstatefulset.SetTopologySpreadConstraints(topologySpreadConstraints),
		k8sstatefulset.SetServiceAccount(serviceAccountName),
		k8sstatefulset.SetSecurityContext(buildPodSecurityContext()),
		k8sstatefulset.SetRollingUpdateStrategyType(),
		k8sstatefulset.SetImagePullSecrets(dk.CustomPullSecretReferences()),
		setVolumes(dk),
		setPersistentVolumeClaim(dk),
	)
	if err != nil {
		k8sconditions.SetKubeAPIError(dk.Conditions(), extensionControllerStatefulSetConditionType, err)

		return err
	}

	_, err = k8sstatefulset.Query(r.client, r.apiReader).WithOwner(dk).CreateOrUpdate(ctx, desiredSts)
	if err != nil {
		log.Info("failed to create/update " + dk.Extensions().GetExecutionControllerStatefulsetName() + " statefulset")
		k8sconditions.SetKubeAPIError(dk.Conditions(), extensionControllerStatefulSetConditionType, err)

		return err
	}

	k8sconditions.SetStatefulSetCreated(dk.Conditions(), extensionControllerStatefulSetConditionType, desiredSts.Name)

	return nil
}

func (r *Reconciler) buildTemplateAnnotations(ctx context.Context, dk *dynakube.DynaKube) (map[string]string, error) {
	secrets := k8ssecret.Query(r.client, r.client)

	tlsSecret, err := secrets.Get(ctx, types.NamespacedName{
		Name:      dk.Extensions().GetTLSSecretName(),
		Namespace: dk.Namespace,
	})
	if err != nil {
		return nil, err
	}

	agTLSData, err := dk.ActiveGateTLSData(ctx, r.apiReader)
	if err != nil && !k8serrors.IsNotFound(err) {
		return nil, err
	}

	templateAnnotations := make(map[string]string)
	maps.Copy(templateAnnotations, k8ssecuritycontext.RemoveAppArmorAnnotation(dk.Spec.Templates.ExtensionExecutionController.Annotations, containerName))

	customConfig, err := r.getCustomConfigData(ctx, dk)
	if err != nil {
		return nil, err
	}

	customCertificates, err := r.getCustomCertificatesData(ctx, dk)
	if err != nil {
		return nil, err
	}

	// only server.crt is mounted from the ActiveGate TLS secret
	// the EEC copies the custom config and custom certificates once on startup, so it has to be restarted when they change
	configurationHash, err := hasher.GenerateSecureHash([]any{tlsSecret.Data, agTLSData[dynakube.TLSServerCrtDataName], customConfig, customCertificates})
	if err != nil {
		return nil, err
	}

	templateAnnotations[api.AnnotationExtensionsConfigurationHash] = configurationHash

	return templateAnnotations, nil
}

func buildAppLabels(dk *dynakube.DynaKube) *k8slabel.AppLabels {
	return k8slabel.NewAppLabels(k8slabel.ExtensionComponentLabel, dk.Name, k8slabel.ExtensionComponentLabel, dk.Spec.Templates.ExtensionExecutionController.ImageRef.Tag)
}

func buildAffinity() corev1.Affinity {
	return k8saffinity.NewMultiArchNodeAffinity()
}

func buildContainer(dk *dynakube.DynaKube, imageURI string) corev1.Container {
	return corev1.Container{
		Name:            containerName,
		Image:           imageURI,
		ImagePullPolicy: dk.Spec.Templates.ExtensionExecutionController.ImageRef.PullPolicy,
		ReadinessProbe: &corev1.Probe{
			HTTPGet: &corev1.HTTPGetAction{
				Path:   "/readyz",
				Port:   intstr.IntOrString{IntVal: consts.ExtensionsDatasourceTargetPort},
				Scheme: "HTTPS",
			},
			InitialDelaySeconds: 15,
			PeriodSeconds:       15,
			FailureThreshold:    3,
			TimeoutSeconds:      2,
			SuccessThreshold:    1,
		},
		SecurityContext: buildSecurityContext(dk),
		Ports: []corev1.ContainerPort{
			{
				Name:          consts.ExtensionsDatasourceTargetPortName,
				ContainerPort: consts.ExtensionsDatasourceTargetPort,
			},
		},
		Env:          buildContainerEnvs(dk),
		Resources:    dk.Spec.Templates.ExtensionExecutionController.Resources,
		VolumeMounts: buildContainerVolumeMounts(dk),
	}
}

func buildSecurityContext(dk *dynakube.DynaKube) *corev1.SecurityContext {
	return &corev1.SecurityContext{
		Capabilities: &corev1.Capabilities{
			Drop: []corev1.Capability{
				"ALL",
			},
		},
		Privileged:               new(false),
		RunAsUser:                new(userGroupID),
		RunAsGroup:               new(userGroupID),
		RunAsNonRoot:             new(true),
		ReadOnlyRootFilesystem:   new(true),
		AllowPrivilegeEscalation: new(false),
		SeccompProfile: &corev1.SeccompProfile{
			Type: corev1.SeccompProfileTypeRuntimeDefault,
		},
		AppArmorProfile: k8ssecuritycontext.GetAppArmorProfile(dk.Spec.Templates.ExtensionExecutionController.Annotations, containerName),
	}
}

func buildPodSecurityContext() *corev1.PodSecurityContext {
	podSecurityContext := &corev1.PodSecurityContext{
		SeccompProfile: &corev1.SeccompProfile{
			Type: corev1.SeccompProfileTypeRuntimeDefault,
		},
	}

	podSecurityContext.FSGroup = new(userGroupID)

	return podSecurityContext
}

func buildContainerEnvs(dk *dynakube.DynaKube) []corev1.EnvVar {
	var prefix string
	if useLegacyMounts(dk) {
		prefix = runtimeMountPath
	}

	containerEnvs := []corev1.EnvVar{
		{Name: envTenantID, Value: dk.Status.ActiveGate.ConnectionInfo.TenantUUID},
		{Name: envServerURL, Value: buildActiveGateServiceName(dk) + "." + dk.Namespace + ":443"},
		{Name: envEECTokenPath, Value: prefix + eecTokenMountPath + "/" + eecConsts.TokenSecretKey},
		{Name: envEECIngestPort, Value: strconv.Itoa(consts.ExtensionsDatasourceTargetPort)},
		{Name: envExtensionsModuleExecPathName, Value: envExtensionsModuleExecPath},
		{Name: envDsInstallDirName, Value: envDsInstallDir},
		{Name: envK8sClusterID, Value: dk.Status.KubeSystemUUID},
		{Name: envK8sClusterName, Value: dk.Status.KubernetesClusterName},
		{Name: envK8sExtServiceURL, Value: serviceURLScheme + dk.Extensions().GetServiceNameFQDN()},
		{Name: envDSTokenPath, Value: prefix + eecTokenMountPath + "/" + consts.DatasourceTokenSecretKey},
		{Name: envHTTPSCertPathPem, Value: prefix + envEECHTTPSCertPathPem},
		{Name: envHTTPSPrivKeyPathPem, Value: prefix + envEECHTTPSPrivKeyPathPem},
	}

	if dk.ActiveGate().HasCaCert() {
		containerEnvs = append(containerEnvs, corev1.EnvVar{Name: envActiveGateTrustedCertName, Value: prefix + envActiveGateTrustedCert})
	}

	if dk.Spec.Templates.ExtensionExecutionController.CustomConfig != "" {
		containerEnvs = append(containerEnvs, corev1.EnvVar{Name: envRuntimeConfigMountPath, Value: prefix + customConfigMountPath + "/" + runtimeConfigurationFilename})
	}

	if dk.Spec.Templates.ExtensionExecutionController.CustomExtensionCertificates != "" {
		containerEnvs = append(containerEnvs, corev1.EnvVar{Name: envCustomCertificateMountPath, Value: prefix + customCertificateMountPath})
	}

	return containerEnvs
}

func buildActiveGateServiceName(dk *dynakube.DynaKube) string {
	return capability.CalculateStatefulSetName(dk.Name)
}

func buildContainerVolumeMounts(dk *dynakube.DynaKube) []corev1.VolumeMount {
	var volumeMounts []corev1.VolumeMount

	if useLegacyMounts(dk) {
		volumeMounts = []corev1.VolumeMount{
			{
				Name:      consts.ExtensionsTokensVolumeName,
				MountPath: runtimeMountPath + eecTokenMountPath,
				ReadOnly:  true,
			},
			{
				Name:      legacyLogVolumeName,
				MountPath: legacyLogMountPath,
				ReadOnly:  false,
			},
			{
				Name:      runtimeVolumeName,
				MountPath: legacyRuntimeMountPath,
				ReadOnly:  false,
			},
			{
				Name:      legacyConfigurationVolumeName,
				MountPath: legacyConfigurationMountPath,
				ReadOnly:  false,
			},
			{
				Name:      httpsCertVolumeName,
				MountPath: runtimeMountPath + httpsCertMountPath,
				ReadOnly:  true,
			},
		}
	} else {
		volumeMounts = []corev1.VolumeMount{
			{
				Name:      consts.ExtensionsTokensVolumeName,
				MountPath: eecTokenMountPath,
				ReadOnly:  true,
			},
			{
				Name:      runtimeVolumeName,
				MountPath: runtimeMountPath,
				ReadOnly:  false,
			},
			{
				Name:      httpsCertVolumeName,
				MountPath: httpsCertMountPath,
				ReadOnly:  true,
			},
		}
	}

	if dk.Spec.Templates.ExtensionExecutionController.CustomConfig != "" {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name: customConfigVolumeName,
			MountPath: func() string {
				var prefix string
				if useLegacyMounts(dk) {
					prefix = runtimeMountPath
				}

				return prefix + customConfigMountPath
			}(),
			ReadOnly: true,
		})
	}

	if dk.ActiveGate().HasCaCert() {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name: activeGateTrustedCertVolumeName,
			MountPath: func() string {
				var prefix string
				if useLegacyMounts(dk) {
					prefix = runtimeMountPath
				}

				return prefix + activeGateTrustedCertMountPath
			}(),
			ReadOnly: true,
		})
	}

	if dk.Spec.Templates.ExtensionExecutionController.CustomExtensionCertificates != "" {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name: customCertificateVolumeName,
			MountPath: func() string {
				var prefix string
				if useLegacyMounts(dk) {
					prefix = runtimeMountPath
				}

				return prefix + customCertificateMountPath
			}(),
			ReadOnly: true,
		})
	}

	return volumeMounts
}

func setVolumes(dk *dynakube.DynaKube) func(o *appsv1.StatefulSet) {
	return func(o *appsv1.StatefulSet) {
		mode := int32(0o640)

		if useLegacyMounts(dk) {
			o.Spec.Template.Spec.Volumes = []corev1.Volume{
				{
					Name: consts.ExtensionsTokensVolumeName,
					Secret: &corev1.SecretVolumeSource{
						SecretName:  dk.Extensions().GetTokenSecretName(),
						DefaultMode: &mode,
					},
				},
				{
					Name:     legacyLogVolumeName,
					EmptyDir: &corev1.EmptyDirVolumeSource{},
				},
				{
					Name:     legacyConfigurationVolumeName,
					EmptyDir: &corev1.EmptyDirVolumeSource{},
				},
				{
					Name: httpsCertVolumeName,
					Secret: &corev1.SecretVolumeSource{
						SecretName:  dk.Extensions().GetTLSSecretName(),
						DefaultMode: &mode,
					},
				},
			}
		} else {
			o.Spec.Template.Spec.Volumes = []corev1.Volume{
				{
					Name: consts.ExtensionsTokensVolumeName,
					Secret: &corev1.SecretVolumeSource{
						SecretName:  dk.Extensions().GetTokenSecretName(),
						DefaultMode: &mode,
					},
				},
				{
					Name: httpsCertVolumeName,
					Secret: &corev1.SecretVolumeSource{
						SecretName:  dk.Extensions().GetTLSSecretName(),
						DefaultMode: &mode,
					},
				},
			}
		}

		if ptr.Deref(dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume, false) {
			o.Spec.Template.Spec.Volumes = append(o.Spec.Template.Spec.Volumes, corev1.Volume{
				Name:     runtimeVolumeName,
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			})
		}

		if dk.Spec.Templates.ExtensionExecutionController.CustomConfig != "" {
			o.Spec.Template.Spec.Volumes = append(o.Spec.Template.Spec.Volumes, corev1.Volume{
				Name: customConfigVolumeName,
				ConfigMap: &corev1.ConfigMapVolumeSource{
					Name: dk.Spec.Templates.ExtensionExecutionController.CustomConfig,
				},
			})
		}

		if dk.ActiveGate().HasCaCert() {
			o.Spec.Template.Spec.Volumes = append(o.Spec.Template.Spec.Volumes, corev1.Volume{
				Name: activeGateTrustedCertVolumeName,
				Secret: &corev1.SecretVolumeSource{
					DefaultMode: &mode,
					SecretName:  dk.ActiveGate().GetTLSSecretName(),
					Items: []corev1.KeyToPath{
						{
							Key:  dynakube.TLSServerCrtDataName,
							Path: dynakube.TLSServerCrtDataName,
						},
					},
				},
			})
		}

		if dk.Spec.Templates.ExtensionExecutionController.CustomExtensionCertificates != "" {
			o.Spec.Template.Spec.Volumes = append(o.Spec.Template.Spec.Volumes, corev1.Volume{
				Name: customCertificateVolumeName,
				Secret: &corev1.SecretVolumeSource{
					SecretName:  dk.Spec.Templates.ExtensionExecutionController.CustomExtensionCertificates,
					DefaultMode: &mode,
				},
			})
		}
	}
}

func setPersistentVolumeClaim(dk *dynakube.DynaKube) func(o *appsv1.StatefulSet) {
	return func(o *appsv1.StatefulSet) {
		if !ptr.Deref(dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume, false) {
			if dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim == nil {
				o.Spec.VolumeClaimTemplates = []corev1.PersistentVolumeClaim{
					{
						Name: runtimeVolumeName,
						Spec: defaultPVCSpec(dk),
					},
				}
			} else {
				o.Spec.VolumeClaimTemplates = []corev1.PersistentVolumeClaim{
					{
						Name: runtimeVolumeName,
						Spec: *dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim,
					},
				}
			}

			o.Spec.PersistentVolumeClaimRetentionPolicy = &appsv1.StatefulSetPersistentVolumeClaimRetentionPolicy{
				WhenDeleted: appsv1.DeletePersistentVolumeClaimRetentionPolicyType,
				WhenScaled:  appsv1.DeletePersistentVolumeClaimRetentionPolicyType,
			}
		}
	}
}

func defaultPVCSpec(dk *dynakube.DynaKube) corev1.PersistentVolumeClaimSpec {
	size := "2Gi"
	if useLegacyMounts(dk) {
		size = "1Gi"
	}

	return corev1.PersistentVolumeClaimSpec{
		AccessModes: []corev1.PersistentVolumeAccessMode{
			corev1.ReadWriteOnce,
		},
		Resources: corev1.VolumeResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceStorage: resource.MustParse(size),
			},
		},
	}
}

func (r *Reconciler) getCustomConfigData(ctx context.Context, dk *dynakube.DynaKube) (map[string]string, error) {
	configMapName := dk.Spec.Templates.ExtensionExecutionController.CustomConfig
	if configMapName == "" {
		return map[string]string{}, nil
	}

	var configMap corev1.ConfigMap

	err := r.apiReader.Get(ctx, types.NamespacedName{Name: configMapName, Namespace: dk.Namespace}, &configMap)
	if k8serrors.IsNotFound(err) {
		return map[string]string{}, nil
	} else if err != nil {
		return nil, errors.WithMessagef(err, "can't get eec custom config from %s configmap", configMapName)
	}

	return configMap.Data, nil
}

func (r *Reconciler) getCustomCertificatesData(ctx context.Context, dk *dynakube.DynaKube) (map[string][]byte, error) {
	secretName := dk.Spec.Templates.ExtensionExecutionController.CustomExtensionCertificates
	if secretName == "" {
		return map[string][]byte{}, nil
	}

	var secret corev1.Secret

	err := r.apiReader.Get(ctx, types.NamespacedName{Name: secretName, Namespace: dk.Namespace}, &secret)
	if k8serrors.IsNotFound(err) {
		return map[string][]byte{}, nil
	} else if err != nil {
		return nil, errors.WithMessagef(err, "can't get eec custom certificates from %s secret", secretName)
	}

	return secret.Data, nil
}
