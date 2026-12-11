// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package targetallocator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"path/filepath"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/image"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/prometheusmonitoring/condition"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/registry"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"
	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	"github.com/Dynatrace/dynatrace-operator/pkg/otelcfg"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8scontainer"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8slabel"
	k8sobject "github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8sdeployment"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/yaml"
)

const (
	insecurePortName = "http-port"
	securePortName   = "https-port"

	configFile = "targetallocator.yaml"

	serviceAccount = "dynatrace-target-allocator"

	configHashAnnotation = "internal.operator.dynatrace.com/allocator-config-hash"

	nonRootID = 65532
)

type Reconciler struct {
	client.Client
	operatorNamespace string
}

func NewReconciler(clt client.Client, operatorNamespace string) *Reconciler {
	return &Reconciler{Client: clt, operatorNamespace: operatorNamespace}
}

type reconcileScope struct {
	// Required for reconcile
	Owner         *prometheusmonitoring.PrometheusMonitoring
	DynaKube      *dynakube.DynaKube
	Spec          *prometheusmonitoring.TargetAllocator
	AppLabels     *k8slabel.Labels
	ImageClient   image.Client
	ConfigMapHash string
	TLSCertHash   string
	Deployment    *appsv1.Deployment
}

func (r *Reconciler) Reconcile(ctx context.Context, pm *prometheusmonitoring.PrometheusMonitoring, dk *dynakube.DynaKube, imageClient image.Client) error {
	ctx, _ = logd.NewFromContext(ctx, "targetallocator")

	scope := &reconcileScope{
		Owner:       pm,
		DynaKube:    dk,
		Spec:        pm.TargetAllocator(),
		AppLabels:   k8slabel.New(k8slabel.OTelTargetAllocatorAppName, pm.Name, ""),
		ImageClient: imageClient,
	}

	var err error

	for _, f := range []func(context.Context, *reconcileScope) error{
		r.reconcileTLSSecret,
		r.reconcileConfigMap,
		r.reconcileDeployment,
		r.reconcileService,
		r.cleanupTLSSecret,
	} {
		if err = f(ctx, scope); err != nil {
			break
		}
	}

	condition.Set(&scope.Owner.Status.Conditions, prometheusmonitoring.TargetAllocatorAvailable, "target allocator",
		func() bool { return k8sdeployment.IsRolloutComplete(scope.Deployment) }, err)

	return err
}

func (r *Reconciler) reconcileTLSSecret(ctx context.Context, s *reconcileScope) error {
	if !s.DynaKube.IsTLSAutomatic() {
		return nil
	}

	issuer := tls.NewIssuer(r, r.operatorNamespace, k8slabel.OTelTargetAllocatorAppName, s.Spec.GetDeploymentName())

	// The certificate is also the client certificate for the self-monitoring collector.
	hash, err := issuer.EnsureServerClientCertSecret(ctx, s.Owner, s.Spec.GetTLSSecretName())
	if err != nil {
		return fmt.Errorf("ensure tls secret: %w", err)
	}

	s.TLSCertHash = hash

	return nil
}

// cleanupTLSSecret runs after reconcileDeployment, so the Secret is only deleted once the pod template no longer mounts it.
func (r *Reconciler) cleanupTLSSecret(ctx context.Context, s *reconcileScope) error {
	if s.DynaKube.IsTLSAutomatic() {
		return nil
	}

	return client.IgnoreNotFound(r.Delete(ctx, &corev1.Secret{Name: s.Spec.GetTLSSecretName(), Namespace: s.Owner.Namespace}))
}

func (r *Reconciler) reconcileConfigMap(ctx context.Context, s *reconcileScope) error {
	log := logd.FromContext(ctx)
	log.Debug("reconciling configmap")

	cfg := Config{
		ListenAddr:         ":8080",
		AllocationStrategy: "consistent-hashing",
		CollectorNamespace: s.Owner.Namespace,
		CollectorSelector: &metav1.LabelSelector{
			MatchLabels: k8slabel.New(k8slabel.OTelScraperAppName, s.Owner.Name, "").AsSelector(),
		},
		FilterStrategy: "relabel-config",
		HTTPS:          buildHTTPSConfig(s.DynaKube),
		PrometheusCR: ScrapeConfig{
			Enabled:                         true,
			ScrapeInterval:                  s.Spec.ScrapeInterval,
			PodMonitorSelector:              s.Spec.CustomResourceSelector,
			PodMonitorNamespaceSelector:     s.Spec.CustomResourceNamespaceSelector,
			ServiceMonitorSelector:          s.Spec.CustomResourceSelector,
			ServiceMonitorNamespaceSelector: s.Spec.CustomResourceNamespaceSelector,
			ScrapeConfigSelector:            s.Spec.CustomResourceSelector,
			ScrapeConfigNamespaceSelector:   s.Spec.CustomResourceNamespaceSelector,
			ProbeSelector:                   s.Spec.CustomResourceSelector,
			ProbeNamespaceSelector:          s.Spec.CustomResourceNamespaceSelector,
			// Protect against the unlikely case that a user did not upgrade their CRD and doesn't have this field.
			DenyFSAccessThroughSMs: ptr.Deref(s.Spec.DenyFSAccessThroughSMs, true),
		},
		Telemetry: buildTelemetry(s.DynaKube),
	}

	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}

	cm := &corev1.ConfigMap{Name: s.Spec.GetDeploymentName(), Namespace: s.Owner.Namespace}

	err = k8sobject.RetryCreateOrUpdate(ctx, r, cm, func() error {
		s.AppLabels.MergeInto(cm)

		cm.Data = map[string]string{configFile: string(data)}

		return controllerutil.SetControllerReference(s.Owner, cm, r.Scheme())
	})
	if err != nil {
		return err
	}

	checksum := sha256.Sum256(data)
	s.ConfigMapHash = hex.EncodeToString(checksum[:])

	return nil
}

// buildHTTPSConfig enables the mTLS listener if TLS is automatic. Only a client with a certificate signed by the
// operator root CA (the scraper) is accepted there, and only there the resolved secrets are served.
func buildHTTPSConfig(dk *dynakube.DynaKube) *HTTPSConfig {
	if !dk.IsTLSAutomatic() {
		return &HTTPSConfig{ListenAddr: ":8443"}
	}

	return &HTTPSConfig{
		Enabled:         true,
		ListenAddr:      ":8443",
		TLSCertFilePath: filepath.Join(prometheusmonitoring.TLSMountPath, corev1.TLSCertKey),
		TLSKeyFilePath:  filepath.Join(prometheusmonitoring.TLSMountPath, corev1.TLSPrivateKeyKey),
		CAFilePath:      filepath.Join(prometheusmonitoring.TLSMountPath, tls.CAKey),
	}
}

type imageResolver struct {
	*prometheusmonitoring.PrometheusMonitoring
}

func (r imageResolver) GetImage() string               { return r.Spec.TargetAllocator.Image }
func (r imageResolver) SetImage(imageURI string)       { r.Status.TargetAllocator.ResolvedImage = imageURI }
func (r imageResolver) PublicRegistryOverride() string { return r.Spec.PublicRegistryOverride }

func (r *Reconciler) reconcileDeployment(ctx context.Context, s *reconcileScope) error {
	log := logd.FromContext(ctx)
	log.Debug("reconciling deployment")

	if err := registry.ResolveImage(ctx, imageResolver{s.Owner}, s.ImageClient, image.TargetAllocator); err != nil {
		return fmt.Errorf("resolve image: %w", err)
	}

	deploy := &appsv1.Deployment{Name: s.Spec.GetDeploymentName(), Namespace: s.Owner.Namespace}

	err := k8sobject.RetryCreateOrUpdate(ctx, r, deploy, func() error {
		if err := mutateDeployment(deploy, s); err != nil {
			return err
		}

		return controllerutil.SetControllerReference(s.Owner, deploy, r.Scheme())
	})
	if err != nil {
		return err
	}

	s.Deployment = deploy

	return nil
}

func (r *Reconciler) reconcileService(ctx context.Context, s *reconcileScope) error {
	log := logd.FromContext(ctx)
	log.Debug("reconciling service")

	svc := &corev1.Service{Name: s.Spec.GetDeploymentName(), Namespace: s.Owner.Namespace}

	return k8sobject.RetryCreateOrUpdate(ctx, r, svc, func() error {
		s.AppLabels.MergeInto(svc)

		svc.Spec.Selector = s.AppLabels.AsSelector()

		// With TLS only the mTLS port is exposed, the plain HTTP port stays for the probes.
		port := corev1.ServicePort{Name: securePortName, Protocol: corev1.ProtocolTCP, Port: 443, TargetPort: intstr.FromString(securePortName)}
		if !s.DynaKube.IsTLSAutomatic() {
			port = corev1.ServicePort{Name: insecurePortName, Protocol: corev1.ProtocolTCP, Port: 80, TargetPort: intstr.FromString(insecurePortName)}
		}

		svc.Spec.Ports = []corev1.ServicePort{port}

		return controllerutil.SetControllerReference(s.Owner, svc, r.Scheme())
	})
}

func mutateDeployment(deploy *appsv1.Deployment, s *reconcileScope) error {
	s.AppLabels.MergeInto(deploy)

	if deploy.Spec.Template.Labels == nil {
		deploy.Spec.Template.Labels = make(map[string]string)
	}

	// merge instead of replace to keep metadata applied by users or kubectl (e.g. restartedAt)
	maps.Copy(deploy.Spec.Template.Labels, s.Spec.Labels)
	maps.Copy(deploy.Spec.Template.Labels, s.AppLabels.AsSelector())

	if deploy.Spec.Template.Annotations == nil {
		deploy.Spec.Template.Annotations = make(map[string]string)
	}

	// merge instead of replace to keep metadata applied by users or kubectl (e.g. restartedAt)
	maps.Copy(deploy.Spec.Template.Annotations, s.Spec.Annotations)
	deploy.Spec.Template.Annotations[configHashAnnotation] = s.ConfigMapHash

	// The listener reloads a re-issued certificate, but the telemetry exporter loads it only at startup.
	if s.DynaKube.IsTLSAutomatic() && s.DynaKube.IsSelfMonitoringEnabled() {
		deploy.Spec.Template.Annotations[tls.CertHashAnnotation] = s.TLSCertHash
	} else {
		delete(deploy.Spec.Template.Annotations, tls.CertHashAnnotation)
	}

	if s.Spec.Replicas != nil {
		deploy.Spec.Replicas = s.Spec.Replicas
	}

	deploy.Spec.Strategy = k8sdeployment.MergeStrategy(deploy.Spec.Strategy, s.Spec.Strategy)

	selector := &metav1.LabelSelector{MatchLabels: s.AppLabels.AsSelector()}
	if deploy.ResourceVersion != "" && !equality.Semantic.DeepEqual(deploy.Spec.Selector, selector) {
		return fmt.Errorf("deployment selector changed: %w", k8sobject.ErrRecreate)
	}

	deploy.Spec.Selector = selector
	deploy.Spec.Template.Spec.ServiceAccountName = serviceAccount
	deploy.Spec.Template.Spec.AutomountServiceAccountToken = new(true)
	deploy.Spec.Template.Spec.Affinity = s.Spec.Affinity
	deploy.Spec.Template.Spec.NodeSelector = s.Spec.NodeSelector
	deploy.Spec.Template.Spec.PriorityClassName = s.Spec.PriorityClassName
	deploy.Spec.Template.Spec.Tolerations = s.Spec.Tolerations
	deploy.Spec.Template.Spec.TopologySpreadConstraints = s.Spec.TopologySpreadConstraints
	deploy.Spec.Template.Spec.ImagePullSecrets = s.DynaKube.CustomPullSecretReferences()
	// fsGroup lets the container (RunAsGroup nonRootID) read the group-readable private key of the TLS volume.
	deploy.Spec.Template.Spec.SecurityContext = &corev1.PodSecurityContext{FSGroup: new(int64(nonRootID))}
	deploy.Spec.Template.Spec.Volumes = append(buildVolumes(s), s.Spec.Volumes.AsCoreV1()...)
	deploy.Spec.Template.Spec.Containers = []corev1.Container{
		buildContainer(s.Spec, s.Owner.Status.TargetAllocator.ResolvedImage, buildEnv(s), buildVolumeMounts(s.DynaKube), k8scontainer.GetFirstInPodSpec(&deploy.Spec.Template.Spec)),
	}

	return nil
}

// Build the container for the target allocator. The created container should only cause an update if a mandated value changed.
func buildContainer(spec *prometheusmonitoring.TargetAllocator, imageURI string, env []corev1.EnvVar, mounts []corev1.VolumeMount, current corev1.Container) corev1.Container {
	currentLivenessProbe := ptr.Deref(current.LivenessProbe, corev1.Probe{})
	currentReadinessProbe := ptr.Deref(current.ReadinessProbe, corev1.Probe{})

	imagePullPolicy := spec.ImagePullPolicy
	if imagePullPolicy == "" {
		imagePullPolicy = current.ImagePullPolicy
	}

	return corev1.Container{
		Name:            prometheusmonitoring.TargetAllocatorContainerName,
		Image:           imageURI,
		ImagePullPolicy: imagePullPolicy,
		Args:            spec.SanitizedArgs(),
		Ports: []corev1.ContainerPort{
			{Name: insecurePortName, ContainerPort: 8080, Protocol: corev1.ProtocolTCP},
			{Name: securePortName, ContainerPort: 8443, Protocol: corev1.ProtocolTCP},
		},
		VolumeMounts: append(mounts, spec.VolumeMounts...),
		Env:          append(env, spec.Env...),
		Resources:    spec.Resources,
		SecurityContext: &corev1.SecurityContext{
			Privileged:               new(false),
			AllowPrivilegeEscalation: new(false),
			RunAsNonRoot:             new(true),
			RunAsUser:                new(int64(nonRootID)),
			RunAsGroup:               new(int64(nonRootID)),
			ReadOnlyRootFilesystem:   new(true),
			SeccompProfile: &corev1.SeccompProfile{
				Type: corev1.SeccompProfileTypeRuntimeDefault,
			},
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{
					"ALL",
				},
			},
		},
		LivenessProbe: &corev1.Probe{
			HTTPGet: &corev1.HTTPGetAction{
				Scheme: corev1.URISchemeHTTP,
				Path:   "/livez",
				Port:   intstr.FromString(insecurePortName),
			},
			InitialDelaySeconds:           15,
			PeriodSeconds:                 20,
			TimeoutSeconds:                currentLivenessProbe.TimeoutSeconds,
			SuccessThreshold:              currentLivenessProbe.SuccessThreshold,
			FailureThreshold:              currentLivenessProbe.FailureThreshold,
			TerminationGracePeriodSeconds: currentLivenessProbe.TerminationGracePeriodSeconds,
		},
		ReadinessProbe: &corev1.Probe{
			HTTPGet: &corev1.HTTPGetAction{
				Scheme: corev1.URISchemeHTTP,
				Path:   "/readyz",
				Port:   intstr.FromString(insecurePortName),
			},
			InitialDelaySeconds:           5,
			PeriodSeconds:                 10,
			TimeoutSeconds:                currentReadinessProbe.TimeoutSeconds,
			SuccessThreshold:              currentReadinessProbe.SuccessThreshold,
			FailureThreshold:              currentReadinessProbe.FailureThreshold,
			TerminationGracePeriodSeconds: currentReadinessProbe.TerminationGracePeriodSeconds,
		},
		TerminationMessagePath:   current.TerminationMessagePath,
		TerminationMessagePolicy: current.TerminationMessagePolicy,
	}
}

func buildVolumes(s *reconcileScope) []corev1.Volume {
	volumes := []corev1.Volume{
		{
			Name: prometheusmonitoring.ConfigVolumeName,
			ConfigMap: &corev1.ConfigMapVolumeSource{
				Name: s.Spec.GetDeploymentName(),
				Items: []corev1.KeyToPath{
					{Key: configFile, Path: configFile},
				},
				DefaultMode: new(int32(0o644)),
			},
		},
	}

	if s.DynaKube.IsTLSAutomatic() {
		volumes = append(volumes, corev1.Volume{
			Name: prometheusmonitoring.TLSVolumeName,
			Secret: &corev1.SecretVolumeSource{
				SecretName: s.Spec.GetTLSSecretName(),
				// Group-readable, the file holds the private key.
				DefaultMode: new(int32(0o440)),
			},
		})
	}

	return volumes
}

func buildVolumeMounts(dk *dynakube.DynaKube) []corev1.VolumeMount {
	mounts := []corev1.VolumeMount{
		{Name: prometheusmonitoring.ConfigVolumeName, MountPath: prometheusmonitoring.ConfigMountDir, ReadOnly: true},
	}

	if dk.IsTLSAutomatic() {
		mounts = append(mounts, corev1.VolumeMount{Name: prometheusmonitoring.TLSVolumeName, MountPath: prometheusmonitoring.TLSMountPath, ReadOnly: true})
	}

	return mounts
}

func buildEnv(s *reconcileScope) []corev1.EnvVar {
	env := k8senv.AppendGoMemoryLimit([]corev1.EnvVar{{Name: "OTELCOL_NAMESPACE", Value: s.Owner.Namespace}}, s.Spec.Resources)

	return append(env, buildTelemetryTLSEnv(s.DynaKube)...)
}

// buildTelemetryTLSEnv configures the TLS of the telemetry exporter. The target allocator does not apply the tls section
// of its telemetry config to the otlp_http exporter, so the exporter falls back to the standard OTLP environment variables.
func buildTelemetryTLSEnv(dk *dynakube.DynaKube) []corev1.EnvVar {
	if !dk.IsSelfMonitoringEnabled() || !dk.IsTLSAutomatic() {
		return nil
	}

	files := otelcfg.NewTelemetryTLS(prometheusmonitoring.TLSMountPath)

	return []corev1.EnvVar{
		{Name: "OTEL_EXPORTER_OTLP_CERTIFICATE", Value: files.CAFile},
		{Name: "OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE", Value: files.CertFile},
		{Name: "OTEL_EXPORTER_OTLP_CLIENT_KEY", Value: files.KeyFile},
	}
}
