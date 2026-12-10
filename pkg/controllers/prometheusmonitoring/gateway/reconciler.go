// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/types"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/image"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/token"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/prometheusmonitoring/condition"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/registry"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"
	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	"github.com/Dynatrace/dynatrace-operator/pkg/otelcfg"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/hasher"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8scontainer"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8slabel"
	k8sobject "github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8sstatefulset"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

const (
	// gatewayConfigKey is the ConfigMap data key holding the rendered OTel Collector config,
	// mounted as relay.yaml (see --config=/conf/relay.yaml on the container).
	gatewayConfigKey     = "relay"
	configHashAnnotation = "internal.operator.dynatrace.com/gateway-config-hash"

	proxyHashAnnotation = "internal.operator.dynatrace.com/gateway-proxy-hash"

	otlpPortName = "otlp"

	serviceAccountName = "dynatrace-prometheus-gateway"

	// otelCollectorNonRootUser is the "nonroot" UID/GID the gateway image runs as.
	otelCollectorNonRootUser = 10001

	relayConfigFile = "relay.yaml"

	// Mounted as a directory, not subPath: subPath mounts don't receive live Secret
	// updates, which would break token rotation.
	tokenFileName = "data-ingest-token"

	tlsReloadInterval = "1m"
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
	Spec          *prometheusmonitoring.Gateway
	AppLabels     *k8slabel.Labels
	ImageClient   image.Client
	ConfigMapHash string
	TLSCertHash   string
	StatefulSet   *appsv1.StatefulSet
}

func (r *Reconciler) Reconcile(ctx context.Context, pm *prometheusmonitoring.PrometheusMonitoring, dk *dynakube.DynaKube, imageClient image.Client) error {
	ctx, _ = logd.NewFromContext(ctx, "gateway")

	scope := &reconcileScope{
		Owner:       pm,
		DynaKube:    dk,
		Spec:        pm.Gateway(),
		AppLabels:   k8slabel.New(k8slabel.OTelGatewayAppName, pm.Name, ""),
		ImageClient: imageClient,
	}

	var err error

	for _, f := range []func(context.Context, *reconcileScope) error{
		r.reconcileTLSSecret,
		r.reconcileConfigMap,
		r.reconcileStatefulset,
		r.reconcileService,
		r.cleanupTLSSecret,
	} {
		if err = f(ctx, scope); err != nil {
			break
		}
	}

	condition.Set(&scope.Owner.Status.Conditions, prometheusmonitoring.GatewayAvailable, "gateway",
		func() bool { return k8sstatefulset.IsRolloutComplete(scope.StatefulSet) }, err)

	return err
}

type imageResolver struct {
	*prometheusmonitoring.PrometheusMonitoring
}

func (r imageResolver) GetImage() string               { return r.Spec.Gateway.Image }
func (r imageResolver) SetImage(imageURI string)       { r.Status.Gateway.ResolvedImage = imageURI }
func (r imageResolver) PublicRegistryOverride() string { return r.Spec.PublicRegistryOverride }

func (r *Reconciler) reconcileTLSSecret(ctx context.Context, s *reconcileScope) error {
	if !s.DynaKube.IsTLSAutomatic() {
		return nil
	}

	issuer := tls.NewIssuer(r, r.operatorNamespace, k8slabel.OTelGatewayAppName, s.Spec.GetStatefulSetName())

	// The certificate is also the client certificate for the self-monitoring collector.
	hash, err := issuer.EnsureServerClientCertSecret(ctx, s.Owner, s.Spec.GetTLSSecretName())
	if err != nil {
		return fmt.Errorf("ensure tls secret: %w", err)
	}

	s.TLSCertHash = hash

	return nil
}

// cleanupTLSSecret runs after reconcileStatefulset, so the Secret is only deleted once the pod template no longer mounts it.
func (r *Reconciler) cleanupTLSSecret(ctx context.Context, s *reconcileScope) error {
	if s.DynaKube.IsTLSAutomatic() {
		return nil
	}

	return client.IgnoreNotFound(r.Delete(ctx, &corev1.Secret{Name: s.Spec.GetTLSSecretName(), Namespace: s.Owner.Namespace}))
}

func (r *Reconciler) reconcileConfigMap(ctx context.Context, s *reconcileScope) error {
	name := s.Spec.GetStatefulSetName()

	rendered, err := renderGatewayConfig(buildGatewayConfigData(s.DynaKube))
	if err != nil {
		return fmt.Errorf("render gateway config: %w", err)
	}

	cm := &corev1.ConfigMap{Name: name, Namespace: s.Owner.Namespace}

	err = k8sobject.RetryCreateOrUpdate(ctx, r, cm, func() error {
		s.AppLabels.MergeInto(cm)
		cm.Data = map[string]string{gatewayConfigKey: rendered}

		return controllerutil.SetControllerReference(s.Owner, cm, r.Scheme())
	})
	if err != nil {
		return err
	}

	s.ConfigMapHash, err = hasher.GenerateSecureHash(rendered)
	if err != nil {
		return fmt.Errorf("hash gateway config: %w", err)
	}

	return nil
}

type gatewayConfigData struct {
	Endpoint           string
	CustomCAPath       string
	ResourceAttributes map[string]string
	TLS                otelcfg.ReceiverOpts

	// SelfMonitoringEndpoint is the OTLP/HTTP base URL the collector exports its own metrics to. Empty disables it.
	SelfMonitoringEndpoint string
	SelfMonitoringTLS      otelcfg.TelemetryTLS
}

// buildGatewayConfigData resolves the DynaKube-derived inputs to the relay.yaml template.
func buildGatewayConfigData(dk *dynakube.DynaKube) gatewayConfigData {
	data := gatewayConfigData{
		Endpoint:           dk.APIURL() + "/v2/otlp",
		ResourceAttributes: dk.GetResourceAttributes(),
	}

	if dk.IsSelfMonitoringEnabled() {
		data.SelfMonitoringEndpoint = dk.SelfMonitoringOTLPEndpoint()

		if dk.IsTLSAutomatic() {
			data.SelfMonitoringTLS = otelcfg.NewTelemetryTLS(prometheusmonitoring.TLSMountPath)
		}
	}

	if dk.Spec.TrustedCAs != "" {
		data.CustomCAPath = filepath.Join(prometheusmonitoring.TrustedCAMountPath, tls.TrustedCAsFileName)
	}

	if dk.IsTLSAutomatic() {
		data.TLS = otelcfg.ReceiverOpts{
			CertFile:       filepath.Join(prometheusmonitoring.TLSMountPath, corev1.TLSCertKey),
			KeyFile:        filepath.Join(prometheusmonitoring.TLSMountPath, corev1.TLSPrivateKeyKey),
			ReloadInterval: tlsReloadInterval,
			// Only the scrapers, with a client certificate signed by the operator root CA, may send data.
			ClientCAFile: filepath.Join(prometheusmonitoring.TLSMountPath, tls.CAKey),
		}
	}

	return data
}

func renderGatewayConfig(data gatewayConfigData) (string, error) {
	cfg := buildConfig(data)

	b, err := cfg.Marshal()

	return string(b), err
}

func (r *Reconciler) reconcileStatefulset(ctx context.Context, s *reconcileScope) error {
	if err := registry.ResolveImage(ctx, imageResolver{s.Owner}, s.ImageClient, image.Gateway); err != nil {
		return fmt.Errorf("resolve image: %w", err)
	}

	sts := &appsv1.StatefulSet{Name: s.Spec.GetStatefulSetName(), Namespace: s.Owner.Namespace}

	err := k8sobject.RetryCreateOrUpdate(ctx, r, sts, func() error {
		if err := mutateStatefulSet(sts, s); err != nil {
			return err
		}

		return controllerutil.SetControllerReference(s.Owner, sts, r.Scheme())
	})
	if err != nil {
		return err
	}

	s.StatefulSet = sts

	return nil
}

func mutateStatefulSet(sts *appsv1.StatefulSet, s *reconcileScope) error {
	s.AppLabels.MergeInto(sts)

	if sts.Spec.Template.Labels == nil {
		sts.Spec.Template.Labels = make(map[string]string)
	}

	// merge instead of replace to keep metadata applied by users or kubectl (e.g. restartedAt)
	maps.Copy(sts.Spec.Template.Labels, s.Spec.Labels)
	maps.Copy(sts.Spec.Template.Labels, s.AppLabels.AsSelector())

	if sts.Spec.Template.Annotations == nil {
		sts.Spec.Template.Annotations = make(map[string]string)
	}

	// merge instead of replace to keep metadata applied by users or kubectl (e.g. restartedAt)
	maps.Copy(sts.Spec.Template.Annotations, s.Spec.Annotations)
	sts.Spec.Template.Annotations[configHashAnnotation] = s.ConfigMapHash

	if s.DynaKube.HasProxy() {
		sts.Spec.Template.Annotations[proxyHashAnnotation] = s.DynaKube.Status.ProxyURLHash
	} else {
		delete(sts.Spec.Template.Annotations, proxyHashAnnotation)
	}

	// The receiver reloads a re-issued certificate, but the collector's own telemetry exporter loads it only at startup.
	if s.DynaKube.IsTLSAutomatic() && s.DynaKube.IsSelfMonitoringEnabled() {
		sts.Spec.Template.Annotations[tls.CertHashAnnotation] = s.TLSCertHash
	} else {
		delete(sts.Spec.Template.Annotations, tls.CertHashAnnotation)
	}

	if s.Spec.Replicas != nil {
		sts.Spec.Replicas = s.Spec.Replicas
	}

	sts.Spec.UpdateStrategy = k8sstatefulset.MergeUpdateStrategy(sts.Spec.UpdateStrategy, s.Spec.UpdateStrategy)

	sts.Spec.ServiceName = s.Spec.GetStatefulSetName()

	sts.Spec.PodManagementPolicy = appsv1.ParallelPodManagement

	selector := &metav1.LabelSelector{MatchLabels: s.AppLabels.AsSelector()}
	if sts.ResourceVersion != "" && !equality.Semantic.DeepEqual(sts.Spec.Selector, selector) {
		return fmt.Errorf("statefulset selector changed: %w", k8sobject.ErrRecreate)
	}

	sts.Spec.Selector = selector
	sts.Spec.Template.Spec.ServiceAccountName = serviceAccountName
	sts.Spec.Template.Spec.AutomountServiceAccountToken = new(true)
	// fsGroup lets the container (RunAsGroup nonRootUser) read the token volume via the group
	// bit, so the file doesn't need to be world-readable.
	sts.Spec.Template.Spec.SecurityContext = &corev1.PodSecurityContext{FSGroup: new(int64(otelCollectorNonRootUser))}
	sts.Spec.Template.Spec.Affinity = s.Spec.Affinity
	sts.Spec.Template.Spec.NodeSelector = s.Spec.NodeSelector
	sts.Spec.Template.Spec.PriorityClassName = s.Spec.PriorityClassName
	sts.Spec.Template.Spec.Tolerations = s.Spec.Tolerations
	sts.Spec.Template.Spec.TopologySpreadConstraints = s.Spec.TopologySpreadConstraints
	sts.Spec.Template.Spec.ImagePullSecrets = s.DynaKube.CustomPullSecretReferences()
	sts.Spec.Template.Spec.Volumes = append(buildVolumes(s), s.Spec.Volumes.AsCoreV1()...)
	// The stored container is passed in so buildContainer can preserve apiserver-defaulted
	// fields (e.g. ImagePullPolicy, probe timeouts) and avoid spurious diffs.
	sts.Spec.Template.Spec.Containers = []corev1.Container{
		buildContainer(s, k8scontainer.GetFirstInPodSpec(&sts.Spec.Template.Spec)),
	}

	return nil
}

func buildContainer(s *reconcileScope, current corev1.Container) corev1.Container {
	currentLivenessProbe := ptr.Deref(current.LivenessProbe, corev1.Probe{})
	currentReadinessProbe := ptr.Deref(current.ReadinessProbe, corev1.Probe{})

	imagePullPolicy := s.Spec.ImagePullPolicy
	if imagePullPolicy == "" {
		imagePullPolicy = current.ImagePullPolicy
	}

	probeGet := &corev1.HTTPGetAction{Scheme: corev1.URISchemeHTTP, Path: "/", Port: intstr.FromInt32(otelcfg.ExtensionsHealthCheckPort)}

	return corev1.Container{
		Name:            "gateway",
		Image:           s.Owner.Status.Gateway.ResolvedImage,
		ImagePullPolicy: imagePullPolicy,
		Command:         []string{"/dynatrace-otel-collector"},
		Args:            buildArgs(s),
		Ports: []corev1.ContainerPort{
			{Name: otlpPortName, ContainerPort: otelcfg.OTLPReceiverGRPCPort, Protocol: corev1.ProtocolTCP},
		},
		Env:          append(buildEnv(s), s.Spec.Env...),
		VolumeMounts: append(buildVolumeMounts(s), s.Spec.VolumeMounts...),
		Resources:    s.Spec.Resources,
		SecurityContext: &corev1.SecurityContext{
			Privileged:               new(false),
			AllowPrivilegeEscalation: new(false),
			RunAsNonRoot:             new(true),
			RunAsUser:                new(int64(otelCollectorNonRootUser)),
			RunAsGroup:               new(int64(otelCollectorNonRootUser)),
			ReadOnlyRootFilesystem:   new(true),
			SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		},
		LivenessProbe: &corev1.Probe{
			HTTPGet:                       probeGet,
			InitialDelaySeconds:           15,
			PeriodSeconds:                 20,
			TimeoutSeconds:                currentLivenessProbe.TimeoutSeconds,
			SuccessThreshold:              currentLivenessProbe.SuccessThreshold,
			FailureThreshold:              currentLivenessProbe.FailureThreshold,
			TerminationGracePeriodSeconds: currentLivenessProbe.TerminationGracePeriodSeconds,
		},
		ReadinessProbe: &corev1.Probe{
			HTTPGet:                       probeGet,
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

// buildArgs puts the operator-managed config flag first and appends any user-supplied
// args from .spec.gateway.args after it.
func buildArgs(s *reconcileScope) []string {
	userArgs := s.Spec.SanitizedArgs()

	args := make([]string, 0, 1+len(userArgs))
	args = append(args, "--config="+filepath.Join(prometheusmonitoring.ConfigMountDir, relayConfigFile))

	return append(args, userArgs...)
}

func buildEnv(s *reconcileScope) []corev1.EnvVar {
	dk := s.DynaKube

	envs := k8senv.AppendGoMemoryLimit([]corev1.EnvVar{
		{
			Name: "MY_POD_IP",
			ValueFrom: &corev1.EnvVarSource{
				// APIVersion must be set explicitly: the API server defaults it to "v1" on
				// storage, so omitting it here would cause a reconcile diff on every iteration.
				FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "status.podIP"},
			},
		},
		{Name: "K8S_CLUSTER_NAME", Value: dk.Status.KubernetesClusterName},
	}, s.Spec.Resources)

	if dk.HasProxy() {
		envs = append(
			envs,
			proxyEnv("HTTPS_PROXY", dk.Spec.Proxy),
			proxyEnv("HTTP_PROXY", dk.Spec.Proxy),
			corev1.EnvVar{Name: "NO_PROXY", Value: noProxyValue(dk)},
		)
	}

	return envs
}

func proxyEnv(name string, src *types.ValueSource) corev1.EnvVar {
	if src.ValueFrom != "" {
		return corev1.EnvVar{
			Name: name,
			ValueFrom: &corev1.EnvVarSource{
				SecretKeyRef: &corev1.SecretKeySelector{
					Name: src.ValueFrom,
					Key:  dynakube.ProxyKey,
				},
			},
		}
	}

	return corev1.EnvVar{Name: name, Value: src.Value}
}

func noProxyValue(dk *dynakube.DynaKube) string {
	values := []string{"$(KUBERNETES_SERVICE_HOST)", "kubernetes.default"} //nolint:prealloc

	// The gateway exports its own telemetry to the in-cluster self-monitoring collector,
	// which an external proxy cannot reach.
	if dk.IsSelfMonitoringEnabled() {
		endpoint, err := url.Parse(dk.SelfMonitoringOTLPEndpoint())
		if err == nil {
			values = append(values, endpoint.Hostname())
		}
	}

	noProxyHosts := dk.GetNoProxyHosts()
	values = append(values, noProxyHosts...)

	return strings.Join(values, ",")
}

func buildVolumes(s *reconcileScope) []corev1.Volume {
	dk := s.DynaKube

	// DefaultMode is set explicitly (matching what the apiserver defaults it to) so a freshly-built
	// Volume compares equal to the stored, already-defaulted one on the next reconcile — otherwise
	// every reconcile sees a nil-vs-0644 diff and issues a spurious Update.
	defaultMode := new(int32(0o644))

	volumes := []corev1.Volume{
		{
			Name: prometheusmonitoring.ConfigVolumeName,
			ConfigMap: &corev1.ConfigMapVolumeSource{
				Name:        s.Spec.GetStatefulSetName(),
				Items:       []corev1.KeyToPath{{Key: gatewayConfigKey, Path: relayConfigFile}},
				DefaultMode: defaultMode,
			},
		},
		{
			Name: prometheusmonitoring.TokenVolumeName,
			Projected: &corev1.ProjectedVolumeSource{
				// Group-readable, not world-readable: the pod's fsGroup grants read access to
				// the container without exposing the file to any other UID.
				DefaultMode: new(int32(0o440)),
				Sources: []corev1.VolumeProjection{
					{
						Secret: &corev1.SecretProjection{
							Name: dk.Tokens(),
							Items: []corev1.KeyToPath{
								{Key: token.DataIngestKey, Path: tokenFileName},
							},
						},
					},
				},
			},
		},
	}

	if dk.Spec.TrustedCAs != "" {
		volumes = append(volumes, corev1.Volume{
			Name: prometheusmonitoring.CACertsVolumeName,
			ConfigMap: &corev1.ConfigMapVolumeSource{
				Name:        dk.Spec.TrustedCAs,
				Items:       []corev1.KeyToPath{{Key: dynakube.TrustedCAKey, Path: tls.TrustedCAsFileName}},
				DefaultMode: defaultMode,
			},
		})
	}

	if dk.IsTLSAutomatic() {
		volumes = append(volumes, corev1.Volume{
			Name: prometheusmonitoring.TLSVolumeName,
			Secret: &corev1.SecretVolumeSource{
				SecretName: s.Spec.GetTLSSecretName(),
				// Group-readable like the token, the file holds the private key.
				DefaultMode: new(int32(0o440)),
			},
		})
	}

	return volumes
}

func buildVolumeMounts(s *reconcileScope) []corev1.VolumeMount {
	dk := s.DynaKube

	mounts := []corev1.VolumeMount{
		{Name: prometheusmonitoring.ConfigVolumeName, MountPath: prometheusmonitoring.ConfigMountDir, ReadOnly: true},
		{Name: prometheusmonitoring.TokenVolumeName, MountPath: prometheusmonitoring.TokenMountPath, ReadOnly: true},
	}

	if dk.Spec.TrustedCAs != "" {
		mounts = append(mounts, corev1.VolumeMount{Name: prometheusmonitoring.CACertsVolumeName, MountPath: prometheusmonitoring.TrustedCAMountPath, ReadOnly: true})
	}

	if dk.IsTLSAutomatic() {
		mounts = append(mounts, corev1.VolumeMount{Name: prometheusmonitoring.TLSVolumeName, MountPath: prometheusmonitoring.TLSMountPath, ReadOnly: true})
	}

	return mounts
}

func (r *Reconciler) reconcileService(ctx context.Context, s *reconcileScope) error {
	svc := &corev1.Service{Name: s.Spec.GetStatefulSetName(), Namespace: s.Owner.Namespace}

	return k8sobject.RetryCreateOrUpdate(ctx, r, svc, func() error {
		s.AppLabels.MergeInto(svc)

		svc.Spec.Selector = s.AppLabels.AsSelector()
		svc.Spec.Ports = []corev1.ServicePort{
			{
				Name:        otlpPortName,
				Protocol:    corev1.ProtocolTCP,
				Port:        otelcfg.OTLPReceiverGRPCPort,
				AppProtocol: new("grpc"),
				TargetPort:  intstr.FromString(otlpPortName),
			},
		}

		return controllerutil.SetControllerReference(s.Owner, svc, r.Scheme())
	})
}
