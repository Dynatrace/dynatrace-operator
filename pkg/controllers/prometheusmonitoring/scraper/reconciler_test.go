// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package scraper

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/status"
	apitypes "github.com/Dynatrace/dynatrace-operator/pkg/api/types"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	operatortls "github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/certificates"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8slabel"
	"github.com/Dynatrace/dynatrace-operator/test/helpers"
	imagemock "github.com/Dynatrace/dynatrace-operator/test/mocks/pkg/clients/dynatrace/image"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const (
	testImage = "registry.example.com/scraper:1.2.3"
	// testOperatorNamespace differs from the namespace of the PrometheusMonitoring, so the tests prove that the CA is
	// read from the operator namespace, while the client certificate is written next to the scraper.
	testOperatorNamespace = "operator"
)

// newClientWithCA returns a fake client holding the operator root CA, created the way the Operator does at startup.
func newClientWithCA(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()

	clt := fake.NewClient(objs...)
	_, err := operatortls.NewController(clt, testOperatorNamespace).Reconcile(t.Context(), reconcile.Request{})
	require.NoError(t, err)

	return clt
}

func newTestPM(name, namespace string) *prometheusmonitoring.PrometheusMonitoring {
	return &prometheusmonitoring.PrometheusMonitoring{
		Name: name, Namespace: namespace, UID: types.UID("pm-uid"),
		Spec: prometheusmonitoring.PrometheusMonitoringSpec{
			Scraper: prometheusmonitoring.ScraperSpec{
				Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{
						corev1.ResourceMemory: resource.MustParse("250Mi"),
					},
					Requests: corev1.ResourceList{
						corev1.ResourceMemory: resource.MustParse("125Mi"),
					},
				},
				TargetsPollInterval: new(metav1.Duration{Duration: 60 * time.Second}),
			},
		},
	}
}

func newTestScope(pm *prometheusmonitoring.PrometheusMonitoring) *reconcileScope {
	return newTestScopeWithDynaKube(pm, newTestDynaKube())
}

func newTestScopeWithDynaKube(pm *prometheusmonitoring.PrometheusMonitoring, dk *dynakube.DynaKube) *reconcileScope {
	return &reconcileScope{
		Owner:     pm,
		DynaKube:  dk,
		Spec:      pm.Scraper(),
		AppLabels: k8slabel.New(k8slabel.OTelScraperAppName, pm.Name, ""),
	}
}

func newTestDynaKube() *dynakube.DynaKube {
	return &dynakube.DynaKube{Name: "dk", Namespace: "dynatrace"}
}

func createErrorClient(createErr error) client.Client {
	return fake.NewClientWithInterceptors(interceptor.Funcs{
		Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
			return createErr
		},
	})
}

// The condition branch logic is covered by the condition package. What matters here is
// that the scraper wires itself to the right condition type, component name and rollout check.
func TestReconcileCondition(t *testing.T) {
	t.Run("freshly created deployment with no ready replicas -> pending", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Scraper.Image = testImage
		pm.Spec.Scraper.Replicas = new(int32(2))

		r := &Reconciler{Client: newClientWithCA(t), operatorNamespace: testOperatorNamespace}
		require.NoError(t, r.Reconcile(t.Context(), pm, &dynakube.DynaKube{}, nil))

		condition := meta.FindStatusCondition(pm.Status.Conditions, prometheusmonitoring.ScraperAvailable)
		require.NotNil(t, condition)
		assert.Equal(t, metav1.ConditionFalse, condition.Status)
		assert.Equal(t, status.ReasonReconciling, condition.Reason)
		assert.Equal(t, "scraper is pending", condition.Message)
	})

	t.Run("reconcile error -> error, with unwrapped message", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Scraper.Image = testImage

		boom := errors.New("boom")
		r := &Reconciler{Client: createErrorClient(boom)}
		// Off, so the first Create is the ConfigMap's: the client certificate's error path is covered by TestReconcileTLSSecret.
		dk := &dynakube.DynaKube{Spec: dynakube.DynaKubeSpec{TLS: dynakube.TLSSpec{Mode: dynakube.TLSModeOff}}}
		require.Error(t, r.Reconcile(t.Context(), pm, dk, nil))

		condition := meta.FindStatusCondition(pm.Status.Conditions, prometheusmonitoring.ScraperAvailable)
		require.NotNil(t, condition)
		assert.Equal(t, metav1.ConditionFalse, condition.Status)
		assert.Equal(t, status.ReasonError, condition.Reason)
		assert.Equal(t, boom.Error(), condition.Message)
	})
}

func TestReconcileConfigMap(t *testing.T) {
	t.Run("apply spec", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		s := newTestScope(pm)
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileConfigMap(t.Context(), s))

		cm := &corev1.ConfigMap{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, cm))

		helpers.AssertGolden(t, "testdata/configmap.yaml", cm)

		sum := sha256.Sum256([]byte(cm.Data[scraperConfigKey]))
		assert.Equal(t, hex.EncodeToString(sum[:]), s.ConfigMapHash)
	})

	t.Run("self-monitoring telemetry is rendered into the configmap", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		dk := newTestDynaKube()
		dk.Spec.SelfMonitoring = &dynakube.SelfMonitoringSpec{}
		s := newTestScopeWithDynaKube(pm, dk)
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileConfigMap(t.Context(), s))

		cm := &corev1.ConfigMap{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, cm))

		helpers.AssertGolden(t, "testdata/configmap_with_self_monitoring.yaml", cm)
	})

	t.Run("tls off connects to the gateway without TLS", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		dk := newTestDynaKube()
		dk.Spec.TLS.Mode = dynakube.TLSModeOff
		s := newTestScopeWithDynaKube(pm, dk)
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileConfigMap(t.Context(), s))

		cm := &corev1.ConfigMap{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, cm))

		helpers.AssertGolden(t, "testdata/configmap_tls_off.yaml", cm)
	})

	t.Run("merge labels", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		s := newTestScope(pm)
		existing := &corev1.ConfigMap{
			Name:      s.Spec.GetDeploymentName(),
			Namespace: pm.Namespace,
			Labels:    map[string]string{"custom": "value", k8slabel.AppInstanceLabel: "override"}}
		c := fake.NewClient(existing)
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileConfigMap(t.Context(), s))

		cm := &corev1.ConfigMap{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, cm))
		assert.Equal(t, "value", cm.Labels["custom"])
		assert.Equal(t, k8slabel.New(k8slabel.OTelScraperAppName, pm.Name, "").Instance, cm.Labels[k8slabel.AppInstanceLabel])
	})

	t.Run("propagate error", func(t *testing.T) {
		expectErr := errors.New("boom")
		err := (&Reconciler{Client: createErrorClient(expectErr)}).reconcileConfigMap(t.Context(), newTestScope(newTestPM("pm", "dynatrace")))
		require.ErrorIs(t, err, expectErr)
	})
}

func TestReconcileDeployment(t *testing.T) {
	t.Run("unresolvable image", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		s := newTestScope(pm)
		// No explicit image on the spec, so the reconciler falls back to the registry.
		imgClient := imagemock.NewClient(t)
		imgClient.EXPECT().GetComponentLatestInfo(mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("no such component"))
		s.ImageClient = imgClient
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		err := r.reconcileDeployment(t.Context(), s)

		require.Error(t, err)
		assert.Nil(t, s.Deployment)

		getErr := c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, &appsv1.Deployment{})
		assert.True(t, k8serrors.IsNotFound(getErr))
	})

	t.Run("apply spec", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Scraper.Image = testImage
		pm.Spec.Scraper.ImagePullPolicy = corev1.PullAlways
		pm.Spec.Scraper.Replicas = new(int32(3))
		pm.Spec.Scraper.NodeSelector = map[string]string{"disk": "ssd"}
		pm.Spec.Scraper.PriorityClassName = "high-priority"
		pm.Spec.Scraper.Tolerations = []corev1.Toleration{{Key: "k", Operator: corev1.TolerationOpExists}}
		pm.Spec.Scraper.Annotations = map[string]string{"custom": "annotation"}
		pm.Spec.Scraper.Labels = map[string]string{"custom": "label"}
		pm.Spec.Scraper.Args = []string{"--foo=bar"}
		pm.Spec.Scraper.Strategy = appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}
		s := newTestScope(pm)
		s.ConfigMapHash = "deadbeef"
		s.TLSCertHash = "cert-hash"
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileDeployment(t.Context(), s))
		require.NotNil(t, s.Deployment)

		deploy := &appsv1.Deployment{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, deploy))

		helpers.AssertGolden(t, "testdata/deployment.yaml", deploy)
	})

	t.Run("records the resolved image in the status", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Scraper.Image = testImage
		s := newTestScope(pm)
		r := &Reconciler{Client: fake.NewClient()}

		require.NoError(t, r.reconcileDeployment(t.Context(), s))

		assert.Equal(t, testImage, pm.Status.Scraper.ResolvedImage)
	})

	t.Run("recreate on selector change", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Scraper.Image = testImage
		s := newTestScope(pm)
		existing := &appsv1.Deployment{
			Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace,
			Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "old"}}},
		}
		var deletes int
		c := fake.NewClientWithInterceptors(interceptor.Funcs{
			Delete: func(ctx context.Context, client client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				deletes++

				return client.Delete(ctx, obj, opts...)
			},
		}, existing)
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileDeployment(t.Context(), s))
		assert.Equal(t, 1, deletes)

		deploy := &appsv1.Deployment{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, deploy))
		assert.Equal(t, s.AppLabels.AsSelector(), deploy.Spec.Selector.MatchLabels)
	})

	t.Run("no recreate when selector is unchanged", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Scraper.Image = testImage
		s := newTestScope(pm)
		existing := &appsv1.Deployment{
			Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace,
			Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: s.AppLabels.AsSelector()}},
		}
		var deletes int
		c := fake.NewClientWithInterceptors(interceptor.Funcs{
			Delete: func(ctx context.Context, client client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				deletes++

				return client.Delete(ctx, obj, opts...)
			},
		}, existing)
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileDeployment(t.Context(), s))
		assert.Zero(t, deletes)
	})

	t.Run("propagate error", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Scraper.Image = testImage

		expectErr := errors.New("boom")
		err := (&Reconciler{Client: createErrorClient(expectErr)}).reconcileDeployment(t.Context(), newTestScope(pm))
		require.ErrorIs(t, err, expectErr)
	})
}

func TestBuildArgs(t *testing.T) {
	t.Run("config flag only when no user args", func(t *testing.T) {
		s := newTestScope(newTestPM("pm", "dynatrace"))

		assert.Equal(t, []string{"--config=/conf/scraper.yaml"}, buildArgs(s))
	})

	t.Run("user args are appended after the config flag", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Scraper.Args = []string{"--feature-gates=foo", "--set=bar"}
		s := newTestScope(pm)

		assert.Equal(t, []string{"--config=/conf/scraper.yaml", "--feature-gates=foo", "--set=bar"}, buildArgs(s))
	})

	t.Run("user args are sanitized", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Scraper.Args = []string{"--ok=1\nrm -rf /"}
		s := newTestScope(pm)

		args := buildArgs(s)
		require.Len(t, args, 2)
		assert.NotContains(t, args[1], "\n")
	})
}

func TestBuildEnv(t *testing.T) {
	t.Run("pod name and ip are exposed for the collector config", func(t *testing.T) {
		envs := buildEnv(newTestScope(newTestPM("pm", "dynatrace")))

		assert.Equal(t, "metadata.name", findEnv(t, envs, "MY_POD_NAME").ValueFrom.FieldRef.FieldPath)
		assert.Equal(t, "status.podIP", findEnv(t, envs, "MY_POD_IP").ValueFrom.FieldRef.FieldPath)
	})
}

func findEnv(t *testing.T, envs []corev1.EnvVar, name string) corev1.EnvVar {
	t.Helper()

	for _, env := range envs {
		if env.Name == name {
			return env
		}
	}

	t.Fatalf("env var %s not found", name)

	return corev1.EnvVar{}
}

func TestBuildVolumes(t *testing.T) {
	t.Run("tls off: config volume only", func(t *testing.T) {
		s := newTestScope(newTestPM("pm", "dynatrace"))
		s.DynaKube.Spec.TLS.Mode = dynakube.TLSModeOff

		volumes := buildVolumes(s)
		mounts := buildVolumeMounts(s)

		require.Len(t, volumes, 1)
		assert.Equal(t, prometheusmonitoring.ConfigVolumeName, volumes[0].Name)
		assert.Equal(t, "pm-scraper", volumes[0].ConfigMap.Name)
		require.Len(t, mounts, 1)
		assert.Equal(t, prometheusmonitoring.ConfigMountDir, mounts[0].MountPath)
	})

	t.Run("tls automatic: the own client certificate", func(t *testing.T) {
		s := newTestScope(newTestPM("pm", "dynatrace"))

		volumes := buildVolumes(s)
		mounts := buildVolumeMounts(s)

		require.Len(t, volumes, 2)
		assert.Equal(t, prometheusmonitoring.TLSVolumeName, volumes[1].Name)
		require.NotNil(t, volumes[1].Secret)
		// Not the gateway's Secret: the gateway's private key must not reach the scraper.
		assert.Equal(t, "pm-scraper-tls", volumes[1].Secret.SecretName)

		require.Len(t, mounts, 2)
		assert.Equal(t, corev1.VolumeMount{Name: prometheusmonitoring.TLSVolumeName, MountPath: prometheusmonitoring.TLSMountPath, ReadOnly: true}, mounts[1])
	})
}

func TestCertHashAnnotation(t *testing.T) {
	pm := newTestPM("pm", "dynatrace")
	s := newTestScope(pm)
	s.TLSCertHash = "cert-hash"
	deploy := &appsv1.Deployment{}

	require.NoError(t, mutateDeployment(deploy, s))
	assert.Equal(t, "cert-hash", deploy.Spec.Template.Annotations[operatortls.CertHashAnnotation], "a re-issued certificate restarts the scraper, it loads it only at startup")

	s.DynaKube.Spec.TLS.Mode = dynakube.TLSModeOff

	require.NoError(t, mutateDeployment(deploy, s))
	assert.NotContains(t, deploy.Spec.Template.Annotations, operatortls.CertHashAnnotation, "the annotation is merged, so it has to be removed explicitly")
}

func TestReconcileTLSSecret(t *testing.T) {
	secretKey := client.ObjectKey{Name: "pm-scraper-tls", Namespace: "dynatrace"}

	t.Run("tls automatic issues a client certificate", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		c := newClientWithCA(t)
		r := &Reconciler{Client: c, operatorNamespace: testOperatorNamespace}
		s := newTestScope(pm)

		require.NoError(t, r.reconcileTLSSecret(t.Context(), s))

		secret := &corev1.Secret{}
		require.NoError(t, c.Get(t.Context(), secretKey, secret))
		assert.Equal(t, corev1.SecretTypeTLS, secret.Type)
		assert.True(t, metav1.IsControlledBy(secret, pm), "owned by the PrometheusMonitoring, so it is deleted with it")
		assert.Equal(t, secret.Annotations[operatortls.CertHashAnnotation], s.TLSCertHash)

		leaf, err := certificates.ParseCertificatePEM(secret.Data[corev1.TLSCertKey])
		require.NoError(t, err)
		assert.Equal(t, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, leaf.ExtKeyUsage)

		caSecret := &corev1.Secret{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: operatortls.CASecretName, Namespace: testOperatorNamespace}, caSecret))
		assert.Equal(t, caSecret.Data[operatortls.CACertKey], secret.Data[operatortls.CACertKey], "the CA verifies the servers' certificates")
		assert.NotContains(t, secret.Data, operatortls.CAKeyKey)
	})

	t.Run("missing operator root CA", func(t *testing.T) {
		r := &Reconciler{Client: fake.NewClient(), operatorNamespace: testOperatorNamespace}

		err := r.reconcileTLSSecret(t.Context(), newTestScope(newTestPM("pm", "dynatrace")))
		assert.True(t, operatortls.IsCAUnavailable(err))
	})

	t.Run("tls off removes the client certificate", func(t *testing.T) {
		c := fake.NewClient(&corev1.Secret{Name: secretKey.Name, Namespace: secretKey.Namespace})
		r := &Reconciler{Client: c}
		s := newTestScope(newTestPM("pm", "dynatrace"))
		s.DynaKube.Spec.TLS.Mode = dynakube.TLSModeOff

		require.NoError(t, r.reconcileTLSSecret(t.Context(), s))
		require.NoError(t, c.Get(t.Context(), secretKey, &corev1.Secret{}), "kept until the Deployment no longer mounts it")

		require.NoError(t, r.cleanupTLSSecret(t.Context(), s))
		assert.True(t, k8serrors.IsNotFound(c.Get(t.Context(), secretKey, &corev1.Secret{})))

		require.NoError(t, r.cleanupTLSSecret(t.Context(), s), "an absent secret is not an error")
	})
}

func TestMutateDeploymentIsIdempotent(t *testing.T) {
	pm := newTestPM("pm", "dynatrace")
	pm.Spec.Scraper.Image = testImage
	s := newTestScope(pm)
	s.DynaKube.Spec.CustomPullSecret = "custom-pull-secret"

	deploy := &appsv1.Deployment{}
	require.NoError(t, mutateDeployment(deploy, s))
	first := deploy.DeepCopy()

	require.NoError(t, mutateDeployment(deploy, s))

	assert.Equal(t, first, deploy)
}

func TestImagePullSecrets(t *testing.T) {
	t.Setenv(k8senv.DTOperatorPullSecretEnvName, "")

	t.Run("no pull secrets when the DynaKube has no custom pull secret", func(t *testing.T) {
		deploy := &appsv1.Deployment{}

		require.NoError(t, mutateDeployment(deploy, newTestScope(newTestPM("pm", "dynatrace"))))

		assert.Empty(t, deploy.Spec.Template.Spec.ImagePullSecrets)
	})

	t.Run("custom pull secret, no tenant registry pull secret", func(t *testing.T) {
		dk := newTestDynaKube()
		dk.Spec.CustomPullSecret = "custom-pull-secret"
		deploy := &appsv1.Deployment{}

		require.NoError(t, mutateDeployment(deploy, newTestScopeWithDynaKube(newTestPM("pm", "dynatrace"), dk)))

		assert.Equal(t, []corev1.LocalObjectReference{{Name: dk.Spec.CustomPullSecret}}, deploy.Spec.Template.Spec.ImagePullSecrets)

		// tenant pull secret not needed for the Prometheus components
		assert.NotContains(t, deploy.Spec.Template.Spec.ImagePullSecrets, corev1.LocalObjectReference{Name: dk.TenantRegistryPullSecretName()})
	})
}

func TestMutateDeploymentKeepsExistingTemplateMetadata(t *testing.T) {
	obj := &appsv1.Deployment{}
	obj.Spec.Template.Annotations = map[string]string{"kubectl.kubernetes.io/restartedAt": "now"}
	obj.Spec.Template.Labels = map[string]string{"user": "label"}

	s := newTestScope(newTestPM("pm", "dynatrace"))
	s.Spec.Annotations = map[string]string{"from": "spec"}
	s.Spec.Labels = map[string]string{"spec": "label"}

	mutateDeployment(obj, s)

	assert.Equal(t, "now", obj.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"])
	assert.Equal(t, "spec", obj.Spec.Template.Annotations["from"])
	assert.Equal(t, "label", obj.Spec.Template.Labels["user"])
	assert.Equal(t, "label", obj.Spec.Template.Labels["spec"])
}

func TestMutateDeploymentCustomEnvVolumes(t *testing.T) {
	newScope := func(spec func(*prometheusmonitoring.PodSpec)) *reconcileScope {
		s := newTestScope(newTestPM("pm", "dynatrace"))
		spec(&s.Spec.PodSpec)

		return s
	}

	t.Run("empty -> only operator-generated entries", func(t *testing.T) {
		obj := &appsv1.Deployment{}
		require.NoError(t, mutateDeployment(obj, newScope(func(*prometheusmonitoring.PodSpec) {})))

		container := obj.Spec.Template.Spec.Containers[0]
		require.NotEmpty(t, container.Env)
		require.NotEmpty(t, container.VolumeMounts)
		require.NotEmpty(t, obj.Spec.Template.Spec.Volumes)
		assert.NotContains(t, envNames(container.Env), "CUSTOM")
		assert.NotContains(t, mountNames(container.VolumeMounts), "custom")
	})

	t.Run("custom entries are appended", func(t *testing.T) {
		obj := &appsv1.Deployment{}
		s := newScope(func(p *prometheusmonitoring.PodSpec) {
			p.Env = []corev1.EnvVar{{Name: "CUSTOM", Value: "1"}}
			p.Volumes = apitypes.Volumes{{Name: "custom", AllowedVolumeSource: apitypes.AllowedVolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}}
			p.VolumeMounts = []corev1.VolumeMount{{Name: "custom", MountPath: "/custom"}}
		})
		require.NoError(t, mutateDeployment(obj, s))

		container := obj.Spec.Template.Spec.Containers[0]
		assert.Equal(t, "CUSTOM", container.Env[len(container.Env)-1].Name)
		assert.Equal(t, "custom", container.VolumeMounts[len(container.VolumeMounts)-1].Name)
		assert.Equal(t, "custom", obj.Spec.Template.Spec.Volumes[len(obj.Spec.Template.Spec.Volumes)-1].Name)
	})

	t.Run("custom env var with an operator-generated name is appended last", func(t *testing.T) {
		base := &appsv1.Deployment{}
		require.NoError(t, mutateDeployment(base, newScope(func(*prometheusmonitoring.PodSpec) {})))
		baseEnv := base.Spec.Template.Spec.Containers[0].Env

		obj := &appsv1.Deployment{}
		s := newScope(func(p *prometheusmonitoring.PodSpec) {
			p.Env = []corev1.EnvVar{{Name: baseEnv[0].Name, Value: "override"}}
		})
		require.NoError(t, mutateDeployment(obj, s))

		env := obj.Spec.Template.Spec.Containers[0].Env
		assert.Len(t, env, len(baseEnv)+1)
		assert.Equal(t, baseEnv, env[:len(baseEnv)])
		assert.Equal(t, corev1.EnvVar{Name: baseEnv[0].Name, Value: "override"}, env[len(env)-1])
	})

	t.Run("template is stable across reconciles", func(t *testing.T) {
		s := newScope(func(p *prometheusmonitoring.PodSpec) {
			p.Env = []corev1.EnvVar{{Name: "CUSTOM", Value: "1"}}
			p.VolumeMounts = []corev1.VolumeMount{{Name: "custom", MountPath: "/custom"}}
		})
		obj := &appsv1.Deployment{}
		require.NoError(t, mutateDeployment(obj, s))
		first := obj.DeepCopy()

		require.NoError(t, mutateDeployment(obj, s))

		assert.Equal(t, first, obj)
	})
}

func envNames(envs []corev1.EnvVar) []string {
	names := make([]string, 0, len(envs))
	for _, e := range envs {
		names = append(names, e.Name)
	}

	return names
}

func mountNames(mounts []corev1.VolumeMount) []string {
	names := make([]string, 0, len(mounts))
	for _, m := range mounts {
		names = append(names, m.Name)
	}

	return names
}

func TestSelfMonitoringTLS(t *testing.T) {
	s := newTestScope(newTestPM("pm", "dynatrace"))
	s.DynaKube.Spec.SelfMonitoring = &dynakube.SelfMonitoringSpec{}

	data := buildScraperConfigData(s)
	assert.True(t, strings.HasPrefix(data.SelfMonitoringEndpoint, "https://"))
	assert.Equal(t, "/tls/auto/tls.key", data.SelfMonitoringTLS.KeyFile)

	s.DynaKube.Spec.TLS.Mode = dynakube.TLSModeOff

	data = buildScraperConfigData(s)
	assert.True(t, strings.HasPrefix(data.SelfMonitoringEndpoint, "http://"))
	assert.Empty(t, data.SelfMonitoringTLS)
}
