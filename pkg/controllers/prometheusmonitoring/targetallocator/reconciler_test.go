// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package targetallocator

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/status"
	apitypes "github.com/Dynatrace/dynatrace-operator/pkg/api/types"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/image"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"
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
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// testOperatorNamespace differs from the namespace of the PrometheusMonitoring, so the tests prove that the CA is
// read from the operator namespace, while the server certificate is written next to the target allocator.
const testOperatorNamespace = "operator"

// newClientWithCA returns a fake client holding the operator root CA, created the way the Operator does at startup.
func newClientWithCA(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()

	clt := fake.NewClient(objs...)
	_, err := tls.NewController(clt, testOperatorNamespace).Reconcile(t.Context(), reconcile.Request{})
	require.NoError(t, err)

	return clt
}

func newTestPM(name, namespace string) *prometheusmonitoring.PrometheusMonitoring {
	return &prometheusmonitoring.PrometheusMonitoring{
		Name: name, Namespace: namespace, UID: types.UID("pm-uid"),
		Spec: prometheusmonitoring.PrometheusMonitoringSpec{
			TargetAllocator: prometheusmonitoring.TargetAllocatorSpec{
				DenyFSAccessThroughSMs: new(true),
				Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{
						corev1.ResourceMemory: resource.MustParse("250Mi"),
					},
					Requests: corev1.ResourceList{
						corev1.ResourceMemory: resource.MustParse("125Mi"),
					},
				},
			},
		},
	}
}

func newTestScope(pm *prometheusmonitoring.PrometheusMonitoring) *reconcileScope {
	return &reconcileScope{
		Owner:     pm,
		DynaKube:  &dynakube.DynaKube{Name: "dk", Namespace: "dynatrace"},
		Spec:      pm.TargetAllocator(),
		AppLabels: k8slabel.New(k8slabel.OTelTargetAllocatorAppName, pm.Name, ""),
	}
}

// The condition branch logic is covered by the condition package. What matters here is
// that the target allocator wires itself to the right condition type, component name and
// rollout check.
func TestReconcileCondition(t *testing.T) {
	t.Run("freshly created deployment with no ready replicas -> pending", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.TargetAllocator.Image = "registry.example.com/target-allocator:1.2.3"
		pm.Spec.TargetAllocator.Replicas = new(int32(2))

		r := &Reconciler{Client: newClientWithCA(t), operatorNamespace: testOperatorNamespace}
		require.NoError(t, r.Reconcile(t.Context(), pm, &dynakube.DynaKube{}, nil))

		condition := meta.FindStatusCondition(pm.Status.Conditions, prometheusmonitoring.TargetAllocatorAvailable)
		require.NotNil(t, condition)
		assert.Equal(t, metav1.ConditionFalse, condition.Status)
		assert.Equal(t, status.ReasonReconciling, condition.Reason)
		assert.Equal(t, "target allocator is pending", condition.Message)
	})

	t.Run("reconcile error -> error, with unwrapped message", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.TargetAllocator.Image = "registry.example.com/target-allocator:1.2.3"

		boom := errors.New("boom")
		clt := fake.NewClientWithInterceptors(interceptor.Funcs{
			Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
				return boom
			},
		})

		// Off, so the first Create is the ConfigMap's: the server certificate's error path is covered by TestReconcileTLSSecret.
		dk := &dynakube.DynaKube{Spec: dynakube.DynaKubeSpec{TLS: dynakube.TLSSpec{Mode: dynakube.TLSModeOff}}}

		r := &Reconciler{Client: clt}
		require.Error(t, r.Reconcile(t.Context(), pm, dk, nil))

		condition := meta.FindStatusCondition(pm.Status.Conditions, prometheusmonitoring.TargetAllocatorAvailable)
		require.NotNil(t, condition)
		assert.Equal(t, metav1.ConditionFalse, condition.Status)
		assert.Equal(t, status.ReasonError, condition.Reason)
		assert.Equal(t, boom.Error(), condition.Message)
	})
}

func TestReconcileConfigMap(t *testing.T) {
	t.Run("apply spec", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.TargetAllocator.ScrapeInterval = new(metav1.Duration{Duration: 5 * time.Minute})
		pm.Spec.TargetAllocator.CustomResourceNamespaceSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"bar": "foo"}}
		pm.Spec.TargetAllocator.CustomResourceSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"foo": "bar"}}
		s := newTestScope(pm)
		s.DynaKube.Spec.SelfMonitoring = &dynakube.SelfMonitoringSpec{}
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileConfigMap(t.Context(), s))

		cm := &corev1.ConfigMap{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, cm))

		helpers.AssertGolden(t, "testdata/configmap.yaml", cm)

		sum := sha256.Sum256([]byte(cm.Data[configFile]))
		assert.Equal(t, hex.EncodeToString(sum[:]), s.ConfigMapHash)
	})

	t.Run("tls off disables the mTLS listener", func(t *testing.T) {
		dk := &dynakube.DynaKube{Spec: dynakube.DynaKubeSpec{TLS: dynakube.TLSSpec{Mode: dynakube.TLSModeOff}}}
		assert.Equal(t, &HTTPSConfig{ListenAddr: ":8443"}, buildHTTPSConfig(dk))
	})

	t.Run("merge labels", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		s := newTestScope(pm)
		existing := &corev1.ConfigMap{
			Name:      s.Spec.GetDeploymentName(),
			Namespace: pm.Namespace,
			Labels:    map[string]string{"custom": "value", k8slabel.AppInstanceLabel: "override"},
		}
		c := fake.NewClient(existing)
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileConfigMap(t.Context(), s))

		cm := &corev1.ConfigMap{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, cm))
		assert.Equal(t, "value", cm.Labels["custom"])
		assert.Equal(t, k8slabel.New(k8slabel.OTelTargetAllocatorAppName, pm.Name, "").Instance, cm.Labels[k8slabel.AppInstanceLabel])
	})

	t.Run("propagate error", func(t *testing.T) {
		expectErr := errors.New("boom")
		err := (&Reconciler{Client: createErrorClient(expectErr)}).reconcileConfigMap(t.Context(), newTestScope(newTestPM("pm", "dynatrace")))
		require.ErrorIs(t, err, expectErr)
	})
}

func TestReconcileDeployment(t *testing.T) {
	t.Run("fleet resolve fails when no imageRef set", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		s := newTestScope(pm)
		imageClient := imagemock.NewClient(t)
		imageClient.EXPECT().GetComponentLatestInfo(mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("no image found"))
		s.ImageClient = imageClient
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		err := r.reconcileDeployment(t.Context(), s)

		require.Error(t, err)
		assert.Nil(t, s.Deployment)

		getErr := c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, &appsv1.Deployment{})
		assert.True(t, k8serrors.IsNotFound(getErr))
	})

	t.Run("resolves image from fleet API when no imageRef set", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		s := newTestScope(pm)
		imageClient := imagemock.NewClient(t)
		imageClient.EXPECT().GetComponentLatestInfo(mock.Anything, image.TargetAllocator, "").Return(&image.Info{URI: "registry.example.com/fleet-ta:latest"}, nil)
		s.ImageClient = imageClient
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileDeployment(t.Context(), s))
		require.NotNil(t, s.Deployment)

		deploy := &appsv1.Deployment{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, deploy))
		assert.Equal(t, "registry.example.com/fleet-ta:latest", deploy.Spec.Template.Spec.Containers[0].Image)
		assert.Equal(t, "registry.example.com/fleet-ta:latest", pm.Status.TargetAllocator.ResolvedImage)
	})

	t.Run("resolves image from fleet API with publicRegistryOverride", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.PublicRegistryOverride = "custom.registry.example.com"
		s := newTestScope(pm)
		imageClient := imagemock.NewClient(t)
		imageClient.EXPECT().GetComponentLatestInfo(mock.Anything, image.TargetAllocator, "custom.registry.example.com").Return(&image.Info{URI: "custom.registry.example.com/fleet-ta:latest"}, nil)
		s.ImageClient = imageClient
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileDeployment(t.Context(), s))
		require.NotNil(t, s.Deployment)

		deploy := &appsv1.Deployment{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, deploy))
		assert.Equal(t, "custom.registry.example.com/fleet-ta:latest", deploy.Spec.Template.Spec.Containers[0].Image)
		assert.Equal(t, "custom.registry.example.com/fleet-ta:latest", pm.Status.TargetAllocator.ResolvedImage)
	})

	t.Run("apply spec", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.TargetAllocator.Image = "registry.example.com/target-allocator:1.2.3"
		pm.Spec.TargetAllocator.ImagePullPolicy = corev1.PullAlways
		pm.Spec.TargetAllocator.Replicas = new(int32(3))
		pm.Spec.TargetAllocator.NodeSelector = map[string]string{"disk": "ssd"}
		pm.Spec.TargetAllocator.PriorityClassName = "high-priority"
		pm.Spec.TargetAllocator.Tolerations = []corev1.Toleration{{Key: "k", Operator: corev1.TolerationOpExists}}
		pm.Spec.TargetAllocator.Annotations = map[string]string{"custom": "annotation"}
		pm.Spec.TargetAllocator.Labels = map[string]string{"custom": "label"}
		pm.Spec.TargetAllocator.Args = []string{"--foo=bar"}
		maxUnavailable := intstr.FromInt32(0)
		pm.Spec.TargetAllocator.Strategy = appsv1.DeploymentStrategy{
			RollingUpdate: &appsv1.RollingUpdateDeployment{MaxUnavailable: &maxUnavailable},
		}
		s := newTestScope(pm)
		s.ConfigMapHash = "deadbeef"
		s.TLSCertHash = "cafe"
		s.DynaKube.Spec.SelfMonitoring = &dynakube.SelfMonitoringSpec{}
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileDeployment(t.Context(), s))
		require.NotNil(t, s.Deployment)

		deploy := &appsv1.Deployment{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, deploy))

		helpers.AssertGolden(t, "testdata/deployment.yaml", deploy)
	})

	t.Run("preserve existing replicas", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.TargetAllocator.Image = "img:1"
		s := newTestScope(pm)
		existing := &appsv1.Deployment{
			Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace,
			Spec: appsv1.DeploymentSpec{
				Replicas: new(int32(5)),
				Selector: &metav1.LabelSelector{MatchLabels: s.AppLabels.AsSelector()},
			},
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

		deploy := &appsv1.Deployment{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, deploy))
		assert.Equal(t, new(int32(5)), deploy.Spec.Replicas)
		assert.Zero(t, deletes)
	})

	t.Run("recreate on selector change", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.TargetAllocator.Image = "img:1"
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

	t.Run("propagate error", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.TargetAllocator.Image = "img:1"
		expectErr := errors.New("boom")
		r := &Reconciler{Client: createErrorClient(expectErr)}

		err := r.reconcileDeployment(t.Context(), newTestScope(pm))

		require.ErrorIs(t, err, expectErr)
	})
}

func TestReconcileService(t *testing.T) {
	t.Run("apply spec", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		s := newTestScope(pm)
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileService(t.Context(), s))

		svc := &corev1.Service{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, svc))

		helpers.AssertGolden(t, "testdata/service.yaml", svc)
	})

	t.Run("tls off exposes only the plain HTTP port", func(t *testing.T) {
		s := newTestScope(newTestPM("pm", "dynatrace"))
		s.DynaKube.Spec.TLS.Mode = dynakube.TLSModeOff
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileService(t.Context(), s))

		svc := &corev1.Service{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: s.Owner.Namespace}, svc))
		require.Len(t, svc.Spec.Ports, 1)
		assert.Equal(t, int32(80), svc.Spec.Ports[0].Port)
		assert.Equal(t, intstr.FromString(insecurePortName), svc.Spec.Ports[0].TargetPort)
	})

	t.Run("merge labels", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		s := newTestScope(pm)
		existing := &corev1.Service{
			Name:      s.Spec.GetDeploymentName(),
			Namespace: pm.Namespace,
			Labels:    map[string]string{"custom": "value", k8slabel.AppInstanceLabel: "override"},
		}
		c := fake.NewClient(existing)
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileService(t.Context(), s))

		svc := &corev1.Service{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetDeploymentName(), Namespace: pm.Namespace}, svc))
		assert.Equal(t, "value", svc.Labels["custom"])
		assert.Equal(t, k8slabel.New(k8slabel.OTelTargetAllocatorAppName, pm.Name, "").Instance, svc.Labels[k8slabel.AppInstanceLabel])
	})

	t.Run("propagate error", func(t *testing.T) {
		expectErr := errors.New("boom")
		err := (&Reconciler{Client: createErrorClient(expectErr)}).reconcileService(t.Context(), newTestScope(newTestPM("pm", "dynatrace")))
		require.ErrorIs(t, err, expectErr)
	})
}

func getLeafUsages(t *testing.T, c client.Client, key client.ObjectKey) []x509.ExtKeyUsage {
	t.Helper()

	secret := &corev1.Secret{}
	require.NoError(t, c.Get(t.Context(), key, secret))

	leaf, err := certificates.ParseCertificatePEM(secret.Data[corev1.TLSCertKey])
	require.NoError(t, err)

	return leaf.ExtKeyUsage
}

func TestReconcileTLSSecret(t *testing.T) {
	secretKey := client.ObjectKey{Name: "pm-allocator-tls", Namespace: "dynatrace"}

	t.Run("tls automatic issues a server certificate for the target allocator Service", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		c := newClientWithCA(t)
		r := &Reconciler{Client: c, operatorNamespace: testOperatorNamespace}

		require.NoError(t, r.reconcileTLSSecret(t.Context(), newTestScope(pm)))

		secret := &corev1.Secret{}
		require.NoError(t, c.Get(t.Context(), secretKey, secret))
		assert.Equal(t, corev1.SecretTypeTLS, secret.Type)
		assert.True(t, metav1.IsControlledBy(secret, pm), "owned by the PrometheusMonitoring, so it is deleted with it")

		leaf, err := certificates.ParseCertificatePEM(secret.Data[corev1.TLSCertKey])
		require.NoError(t, err)
		assert.Contains(t, leaf.DNSNames, "pm-allocator.dynatrace", "the scraper connects to the Service")
		assert.Equal(t, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, leaf.ExtKeyUsage, "the client usage is only needed to send telemetry to the self-monitoring collector")
		assert.NotContains(t, secret.Data, tls.CAPrivateKeyKey)
	})

	t.Run("self-monitoring adds the client usage, toggling it re-issues the certificate", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		c := newClientWithCA(t)
		r := &Reconciler{Client: c, operatorNamespace: testOperatorNamespace}
		s := newTestScope(pm)

		require.NoError(t, r.reconcileTLSSecret(t.Context(), s))
		assert.Equal(t, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, getLeafUsages(t, c, secretKey))
		serverOnlyHash := s.TLSCertHash

		s.DynaKube.Spec.SelfMonitoring = &dynakube.SelfMonitoringSpec{}

		require.NoError(t, r.reconcileTLSSecret(t.Context(), s))
		assert.ElementsMatch(t, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}, getLeafUsages(t, c, secretKey))
		assert.NotEqual(t, serverOnlyHash, s.TLSCertHash)

		s.DynaKube.Spec.SelfMonitoring = nil

		require.NoError(t, r.reconcileTLSSecret(t.Context(), s))
		assert.Equal(t, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, getLeafUsages(t, c, secretKey))
	})

	t.Run("missing operator root CA", func(t *testing.T) {
		r := &Reconciler{Client: fake.NewClient(), operatorNamespace: testOperatorNamespace}

		err := r.reconcileTLSSecret(t.Context(), newTestScope(newTestPM("pm", "dynatrace")))
		assert.True(t, tls.IsCAUnavailable(err))
	})

	t.Run("tls off removes the server certificate and its volume", func(t *testing.T) {
		c := fake.NewClient(&corev1.Secret{Name: secretKey.Name, Namespace: secretKey.Namespace})
		r := &Reconciler{Client: c}
		s := newTestScope(newTestPM("pm", "dynatrace"))
		s.DynaKube.Spec.TLS.Mode = dynakube.TLSModeOff

		require.NoError(t, r.reconcileTLSSecret(t.Context(), s))
		require.NoError(t, c.Get(t.Context(), secretKey, &corev1.Secret{}), "kept until the Deployment no longer mounts it")

		require.NoError(t, r.cleanupTLSSecret(t.Context(), s))
		assert.True(t, k8serrors.IsNotFound(c.Get(t.Context(), secretKey, &corev1.Secret{})))

		require.NoError(t, r.cleanupTLSSecret(t.Context(), s), "an absent secret is not an error")

		deploy := &appsv1.Deployment{}
		require.NoError(t, mutateDeployment(deploy, s))
		assert.NotContains(t, mountNames(deploy.Spec.Template.Spec.Containers[0].VolumeMounts), consts.OTelTLSVolumeName)
		assert.Len(t, deploy.Spec.Template.Spec.Volumes, 1)
	})
}

func TestImagePullSecrets(t *testing.T) {
	t.Setenv(k8senv.DTOperatorPullSecretEnvName, "")

	t.Run("no pull secrets when the DynaKube has no custom pull secret", func(t *testing.T) {
		deploy := &appsv1.Deployment{}

		require.NoError(t, mutateDeployment(deploy, newTestScope(newTestPM("pm", "dynatrace"))))

		assert.Empty(t, deploy.Spec.Template.Spec.ImagePullSecrets)
	})

	t.Run("custom pull secret, no tenant registry pull secret", func(t *testing.T) {
		s := newTestScope(newTestPM("pm", "dynatrace"))
		s.DynaKube.Spec.CustomPullSecret = "custom-pull-secret"
		deploy := &appsv1.Deployment{}

		require.NoError(t, mutateDeployment(deploy, s))

		assert.Equal(t, []corev1.LocalObjectReference{{Name: s.DynaKube.Spec.CustomPullSecret}}, deploy.Spec.Template.Spec.ImagePullSecrets)

		// tenant pull secret not needed for the Prometheus components
		assert.NotContains(t, deploy.Spec.Template.Spec.ImagePullSecrets, corev1.LocalObjectReference{Name: s.DynaKube.TenantRegistryPullSecretName()})
	})
}

func createErrorClient(createErr error) client.Client {
	return fake.NewClientWithInterceptors(interceptor.Funcs{
		Create: func(ctx context.Context, clt client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			return createErr
		},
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

func TestCertHashAnnotation(t *testing.T) {
	s := newTestScope(newTestPM("pm", "dynatrace"))
	s.TLSCertHash = "cert-hash"
	deploy := &appsv1.Deployment{}

	mutateDeployment(deploy, s)
	assert.NotContains(t, deploy.Spec.Template.Annotations, tls.CertHashAnnotation, "without self-monitoring a re-issued certificate is reloaded, no restart needed")

	s.DynaKube.Spec.SelfMonitoring = &dynakube.SelfMonitoringSpec{}

	mutateDeployment(deploy, s)
	assert.Equal(t, "cert-hash", deploy.Spec.Template.Annotations[tls.CertHashAnnotation], "the telemetry exporter loads the client certificate only at startup")

	s.DynaKube.Spec.TLS.Mode = dynakube.TLSModeOff

	mutateDeployment(deploy, s)
	assert.NotContains(t, deploy.Spec.Template.Annotations, tls.CertHashAnnotation, "the annotation is merged, so it has to be removed explicitly")
}

func TestBuildTelemetryTLSEnv(t *testing.T) {
	dk := &dynakube.DynaKube{Name: "dk", Namespace: "dynatrace"}

	assert.Empty(t, buildTelemetryTLSEnv(dk), "without self-monitoring there is no exporter")

	dk.Spec.SelfMonitoring = &dynakube.SelfMonitoringSpec{}

	assert.Equal(t, []corev1.EnvVar{
		{Name: "OTEL_EXPORTER_OTLP_CERTIFICATE", Value: "/tls/auto/ca.crt"},
		{Name: "OTEL_EXPORTER_OTLP_CLIENT_CERTIFICATE", Value: "/tls/auto/tls.crt"},
		{Name: "OTEL_EXPORTER_OTLP_CLIENT_KEY", Value: "/tls/auto/tls.key"},
	}, buildTelemetryTLSEnv(dk))

	dk.Spec.TLS.Mode = dynakube.TLSModeOff

	assert.Empty(t, buildTelemetryTLSEnv(dk), "without tls the endpoint is plain http")
}
