// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package scraper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"net"
	"path/filepath"
	"strconv"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/image"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/prometheusmonitoring/condition"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/registry"
	operatortls "github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"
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
)

const (
	// scraperConfigKey is the ConfigMap data key holding the rendered OTel Collector config,
	// mounted as scraper.yaml (see --config=/conf/scraper.yaml on the container).
	scraperConfigKey     = "scraper"
	scraperConfigFile    = "scraper.yaml"
	configHashAnnotation = "internal.operator.dynatrace.com/scraper-config-hash"

	healthCheckPortName = "health"

	// The TA Service's mTLS and plain HTTP ports, not the container listen ports 8443/8080.
	targetAllocatorHTTPSPort = 443
	targetAllocatorHTTPPort  = 80

	serviceAccountName = "dynatrace-prometheus-scraper"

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
	Owner       *prometheusmonitoring.PrometheusMonitoring
	DynaKube    *dynakube.DynaKube
	Spec        *prometheusmonitoring.Scraper
	AppLabels   *k8slabel.Labels
	ImageClient image.Client
	// Computed during reconcile
	ConfigMapHash string
	TLSCertHash   string
	Deployment    *appsv1.Deployment
}

// Reconcile brings the scraper pool in line with the PrometheusMonitoring spec.
//
// The scraper gets no Service: nothing connects to it. The target allocator finds
// its scrapers by listing pods matching AppLabels, and every other connection the
// scraper makes is outbound.
func (r *Reconciler) Reconcile(ctx context.Context, pm *prometheusmonitoring.PrometheusMonitoring, dk *dynakube.DynaKube, imageClient image.Client) error {
	ctx, _ = logd.NewFromContext(ctx, "scraper")

	scope := &reconcileScope{
		Owner:       pm,
		DynaKube:    dk,
		Spec:        pm.Scraper(),
		AppLabels:   k8slabel.New(k8slabel.OTelScraperAppName, pm.Name, ""),
		ImageClient: imageClient,
	}

	var err error

	for _, f := range []func(context.Context, *reconcileScope) error{
		r.reconcileTLSSecret,
		r.reconcileConfigMap,
		r.reconcileDeployment,
		r.cleanupTLSSecret,
	} {
		if err = f(ctx, scope); err != nil {
			break
		}
	}

	condition.Set(&scope.Owner.Status.Conditions, prometheusmonitoring.ScraperAvailable, "scraper",
		func() bool { return k8sdeployment.IsRolloutComplete(scope.Deployment) }, err)

	return err
}

type imageResolver struct {
	*prometheusmonitoring.PrometheusMonitoring
}

func (r imageResolver) GetImage() string               { return r.Spec.Scraper.Image }
func (r imageResolver) SetImage(imageURI string)       { r.Status.Scraper.ResolvedImage = imageURI }
func (r imageResolver) PublicRegistryOverride() string { return r.Spec.PublicRegistryOverride }

// reconcileTLSSecret issues the client certificate the scraper presents to the target allocator and the gateway.
// Both servers only check that it is signed by the operator root CA, so one certificate covers both connections.
func (r *Reconciler) reconcileTLSSecret(ctx context.Context, s *reconcileScope) error {
	if !s.DynaKube.IsTLSAutomatic() {
		return nil
	}

	issuer := operatortls.NewIssuer(r, r.operatorNamespace, k8slabel.OTelScraperAppName, s.Spec.GetDeploymentName())

	hash, err := issuer.EnsureClientCertSecret(ctx, s.Owner, s.Spec.GetTLSSecretName())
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

	rendered, err := renderScraperConfig(buildScraperConfigData(s))
	if err != nil {
		return fmt.Errorf("render scraper config: %w", err)
	}

	cm := &corev1.ConfigMap{Name: s.Spec.GetDeploymentName(), Namespace: s.Owner.Namespace}

	err = k8sobject.RetryCreateOrUpdate(ctx, r, cm, func() error {
		s.AppLabels.MergeInto(cm)
		cm.Data = map[string]string{scraperConfigKey: rendered}

		return controllerutil.SetControllerReference(s.Owner, cm, r.Scheme())
	})
	if err != nil {
		return err
	}

	checksum := sha256.Sum256([]byte(rendered))
	s.ConfigMapHash = hex.EncodeToString(checksum[:])

	return nil
}

// buildScraperConfigData resolves the owner-derived inputs to the scraper config. The
// target allocator and gateway both expose Services named after their workload, so
// their endpoints follow from the owning PrometheusMonitoring name.
func buildScraperConfigData(s *reconcileScope) scraperConfigData {
	namespace := s.Owner.Namespace
	targetAllocator := serviceAddress(s.Owner.TargetAllocator().GetDeploymentName(), namespace)

	data := scraperConfigData{
		TargetAllocatorEndpoint: "http://" + net.JoinHostPort(targetAllocator, strconv.Itoa(targetAllocatorHTTPPort)),
		GatewayService:          s.Owner.Gateway().GetStatefulSetName() + "." + namespace,
	}

	if s.DynaKube.IsSelfMonitoringEnabled() {
		data.SelfMonitoringEndpoint = s.DynaKube.SelfMonitoringOTLPEndpoint()

		if s.DynaKube.IsTLSAutomatic() {
			data.SelfMonitoringTLS = otelcfg.NewTelemetryTLS(prometheusmonitoring.TLSMountPath)
		}
	}

	if s.DynaKube.IsTLSAutomatic() {
		data.TargetAllocatorEndpoint = "https://" + net.JoinHostPort(targetAllocator, strconv.Itoa(targetAllocatorHTTPSPort))
		data.TLSDir = prometheusmonitoring.TLSMountPath
	}

	if interval := s.Spec.TargetsPollInterval; interval != nil && interval.Duration > 0 {
		data.TargetsPollInterval = s.Spec.TargetsPollInterval.Duration.String()
	}

	return data
}

func serviceAddress(name, namespace string) string {
	return name + "." + namespace
}

func renderScraperConfig(data scraperConfigData) (string, error) {
	cfg := buildConfig(data)

	b, err := cfg.Marshal()

	return string(b), err
}

func (r *Reconciler) reconcileDeployment(ctx context.Context, s *reconcileScope) error {
	log := logd.FromContext(ctx)
	log.Debug("reconciling deployment")

	if err := registry.ResolveImage(ctx, imageResolver{s.Owner}, s.ImageClient, image.Scraper); err != nil {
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

	// The collector loads its certificate and CA only at startup, so the pods have to be restarted when they are re-issued.
	if s.DynaKube.IsTLSAutomatic() {
		deploy.Spec.Template.Annotations[operatortls.CertHashAnnotation] = s.TLSCertHash
	} else {
		delete(deploy.Spec.Template.Annotations, operatortls.CertHashAnnotation)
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
	deploy.Spec.Template.Spec.ServiceAccountName = serviceAccountName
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
	// The stored container is passed in so buildContainer can preserve apiserver-defaulted
	// fields (e.g. ImagePullPolicy, probe timeouts) and avoid spurious diffs.
	deploy.Spec.Template.Spec.Containers = []corev1.Container{
		buildContainer(s, k8scontainer.GetFirstInPodSpec(&deploy.Spec.Template.Spec)),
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
		Name:            "scraper",
		Image:           s.Owner.Status.Scraper.ResolvedImage,
		ImagePullPolicy: imagePullPolicy,
		Command:         []string{"/dynatrace-otel-collector"},
		Args:            buildArgs(s),
		Ports: []corev1.ContainerPort{
			{Name: healthCheckPortName, ContainerPort: otelcfg.ExtensionsHealthCheckPort, Protocol: corev1.ProtocolTCP},
		},
		Env:          append(buildEnv(s), s.Spec.Env...),
		VolumeMounts: append(buildVolumeMounts(s), s.Spec.VolumeMounts...),
		Resources:    s.Spec.Resources,
		SecurityContext: &corev1.SecurityContext{
			Privileged:               new(false),
			AllowPrivilegeEscalation: new(false),
			RunAsNonRoot:             new(true),
			RunAsUser:                new(int64(nonRootID)),
			RunAsGroup:               new(int64(nonRootID)),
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
// args from .spec.scraper.args after it.
func buildArgs(s *reconcileScope) []string {
	userArgs := s.Spec.SanitizedArgs()

	args := make([]string, 0, 1+len(userArgs))
	args = append(args, "--config="+filepath.Join(prometheusmonitoring.ConfigMountDir, scraperConfigFile))

	return append(args, userArgs...)
}

func buildEnv(s *reconcileScope) []corev1.EnvVar {
	return k8senv.AppendGoMemoryLimit([]corev1.EnvVar{
		// APIVersion must be set explicitly: the API server defaults it to "v1" on
		// storage, so omitting it here would cause a reconcile diff on every iteration.
		{
			Name: "MY_POD_NAME",
			ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.name"},
			},
		},
		{
			Name: "MY_POD_IP",
			ValueFrom: &corev1.EnvVarSource{
				FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "status.podIP"},
			},
		},
	}, s.Spec.Resources)
}

func buildVolumes(s *reconcileScope) []corev1.Volume {
	// DefaultMode is set explicitly (matching what the apiserver defaults it to) so a freshly-built
	// Volume compares equal to the stored, already-defaulted one on the next reconcile — otherwise
	// every reconcile sees a nil-vs-0644 diff and issues a spurious Update.
	defaultMode := new(int32(0o644))

	volumes := []corev1.Volume{
		{
			Name: prometheusmonitoring.ConfigVolumeName,
			ConfigMap: &corev1.ConfigMapVolumeSource{
				Name:        s.Spec.GetDeploymentName(),
				Items:       []corev1.KeyToPath{{Key: scraperConfigKey, Path: scraperConfigFile}},
				DefaultMode: defaultMode,
			},
		},
	}

	if s.DynaKube.IsTLSAutomatic() {
		// The client certificate, and the operator root CA that signed the servers' certificates.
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

func buildVolumeMounts(s *reconcileScope) []corev1.VolumeMount {
	mounts := []corev1.VolumeMount{
		{Name: prometheusmonitoring.ConfigVolumeName, MountPath: prometheusmonitoring.ConfigMountDir, ReadOnly: true},
	}

	if s.DynaKube.IsTLSAutomatic() {
		mounts = append(mounts, corev1.VolumeMount{Name: prometheusmonitoring.TLSVolumeName, MountPath: prometheusmonitoring.TLSMountPath, ReadOnly: true})
	}

	return mounts
}
