// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"crypto/x509"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/activegate"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/status"
	apitypes "github.com/Dynatrace/dynatrace-operator/pkg/api/types"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/certificates"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/hasher"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8slabel"
	"github.com/Dynatrace/dynatrace-operator/test/helpers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// testOperatorNamespace differs from the namespace of the PrometheusMonitoring, so the tests prove that the CA is
// read from the operator namespace, while the server certificate is written next to the gateway.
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
	return &prometheusmonitoring.PrometheusMonitoring{Name: name, Namespace: namespace, UID: types.UID("pm-uid")}
}

func newTestScope(pm *prometheusmonitoring.PrometheusMonitoring) *reconcileScope {
	return newTestScopeWithDynaKube(pm, &dynakube.DynaKube{})
}

func newTestScopeWithDynaKube(pm *prometheusmonitoring.PrometheusMonitoring, dk *dynakube.DynaKube) *reconcileScope {
	return &reconcileScope{
		Owner:     pm,
		DynaKube:  dk,
		Spec:      pm.Gateway(),
		AppLabels: k8slabel.New(k8slabel.OTelGatewayAppName, pm.Name, ""),
	}
}

// The condition branch logic is covered by the condition package. What matters here is
// that the gateway wires itself to the right condition type, component name and rollout check.
func TestReconcileCondition(t *testing.T) {
	t.Run("freshly created statefulset with no ready replicas -> pending", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Gateway.Image = "registry.example.com/gateway:1.2.3"
		pm.Spec.Gateway.Replicas = new(int32(2))

		dk := &dynakube.DynaKube{}
		dk.Spec.APIURL = "https://abc12345.live.dynatrace.com/api"

		r := &Reconciler{Client: newClientWithCA(t), operatorNamespace: testOperatorNamespace}
		require.NoError(t, r.Reconcile(t.Context(), pm, dk, nil))

		condition := meta.FindStatusCondition(pm.Status.Conditions, prometheusmonitoring.GatewayAvailable)
		require.NotNil(t, condition)
		assert.Equal(t, metav1.ConditionFalse, condition.Status)
		assert.Equal(t, status.ReasonReconciling, condition.Reason)
		assert.Equal(t, "gateway is pending", condition.Message)
	})

	t.Run("reconcile error -> error, with unwrapped message", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Gateway.Image = "registry.example.com/gateway:1.2.3"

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

		condition := meta.FindStatusCondition(pm.Status.Conditions, prometheusmonitoring.GatewayAvailable)
		require.NotNil(t, condition)
		assert.Equal(t, metav1.ConditionFalse, condition.Status)
		assert.Equal(t, status.ReasonError, condition.Reason)
		assert.Equal(t, boom.Error(), condition.Message)
	})
}

func TestBuildGatewayConfigData(t *testing.T) {
	t.Run("resource attributes are read from the DynaKube", func(t *testing.T) {
		dk := &dynakube.DynaKube{}
		dk.Spec.APIURL = "https://abc12345.live.dynatrace.com/api"
		dk.Spec.ResourceAttributes = map[string]string{"region": "us-east"}

		data := buildGatewayConfigData(dk)

		assert.Equal(t, map[string]string{"region": "us-east"}, data.ResourceAttributes)
	})

	t.Run("no resource attributes set on the DynaKube", func(t *testing.T) {
		dk := &dynakube.DynaKube{}
		dk.Spec.APIURL = "https://abc12345.live.dynatrace.com/api"

		data := buildGatewayConfigData(dk)

		assert.Empty(t, data.ResourceAttributes)
	})
}

func TestReconcileConfigMap(t *testing.T) {
	t.Run("apply spec", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		dk := &dynakube.DynaKube{}
		dk.Spec.APIURL = "https://abc12345.live.dynatrace.com/api"
		s := newTestScopeWithDynaKube(pm, dk)
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileConfigMap(t.Context(), s))

		cm := &corev1.ConfigMap{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace}, cm))

		helpers.AssertGolden(t, filepath.Join("testdata", "configmap.yaml"), cm)

		expectedHash, err := hasher.GenerateSecureHash(cm.Data[gatewayConfigKey])
		require.NoError(t, err)
		assert.Equal(t, expectedHash, s.ConfigMapHash)
	})

	t.Run("resource attributes are rendered into the configmap", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		dk := &dynakube.DynaKube{}
		dk.Spec.APIURL = "https://abc12345.live.dynatrace.com/api"
		dk.Spec.ResourceAttributes = map[string]string{"favorite.coffee": "espresso", "deploy.mood": "yolo"}
		s := newTestScopeWithDynaKube(pm, dk)
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileConfigMap(t.Context(), s))

		cm := &corev1.ConfigMap{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace}, cm))
		helpers.AssertGolden(t, filepath.Join("testdata", "configmap_with_resource_attributes.yaml"), cm)
	})

	t.Run("self-monitoring telemetry is rendered into the configmap", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		dk := &dynakube.DynaKube{Name: "dk"}
		dk.Spec.APIURL = "https://abc12345.live.dynatrace.com/api"
		dk.Spec.SelfMonitoring = &dynakube.SelfMonitoringSpec{}
		s := newTestScopeWithDynaKube(pm, dk)
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileConfigMap(t.Context(), s))

		cm := &corev1.ConfigMap{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace}, cm))
		helpers.AssertGolden(t, filepath.Join("testdata", "configmap_with_self_monitoring.yaml"), cm)
	})

	t.Run("tls off serves plain gRPC", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		dk := &dynakube.DynaKube{}
		dk.Spec.APIURL = "https://abc12345.live.dynatrace.com/api"
		dk.Spec.TLS.Mode = dynakube.TLSModeOff
		s := newTestScopeWithDynaKube(pm, dk)
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileConfigMap(t.Context(), s))

		cm := &corev1.ConfigMap{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace}, cm))
		helpers.AssertGolden(t, filepath.Join("testdata", "configmap_tls_off.yaml"), cm)
	})

	t.Run("changing resource attributes changes the config hash, triggering a rollout", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		dk := &dynakube.DynaKube{}
		dk.Spec.APIURL = "https://abc12345.live.dynatrace.com/api"
		s := newTestScopeWithDynaKube(pm, dk)
		r := &Reconciler{Client: fake.NewClient()}

		require.NoError(t, r.reconcileConfigMap(t.Context(), s))
		hashBefore := s.ConfigMapHash

		dk.Spec.ResourceAttributes = map[string]string{"region": "us-east"}
		require.NoError(t, r.reconcileConfigMap(t.Context(), s))
		hashAfter := s.ConfigMapHash

		assert.NotEqual(t, hashBefore, hashAfter)
	})

	t.Run("merge labels", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		s := newTestScope(pm)
		existing := &corev1.ConfigMap{
			Name:      s.Spec.GetStatefulSetName(),
			Namespace: pm.Namespace,
			Labels:    map[string]string{"custom": "value", k8slabel.AppInstanceLabel: "override"}}
		c := fake.NewClient(existing)
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileConfigMap(t.Context(), s))

		cm := &corev1.ConfigMap{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace}, cm))
		assert.Equal(t, "value", cm.Labels["custom"])
		assert.Equal(t, pm.Name, cm.Labels[k8slabel.AppInstanceLabel])
	})

	t.Run("propagate error", func(t *testing.T) {
		expectErr := errors.New("boom")
		err := (&Reconciler{Client: createErrorClient(expectErr)}).reconcileConfigMap(t.Context(), newTestScope(newTestPM("pm", "dynatrace")))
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
	secretKey := client.ObjectKey{Name: "pm-gateway-tls", Namespace: "dynatrace"}

	t.Run("tls automatic issues a server certificate for the gateway Service", func(t *testing.T) {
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
		assert.ElementsMatch(t, []string{"pm-gateway", "pm-gateway.dynatrace", "pm-gateway.dynatrace.svc", "pm-gateway.dynatrace.svc.cluster.local"}, leaf.DNSNames)
		assert.Equal(t, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, leaf.ExtKeyUsage, "the client usage is only needed to send telemetry to the self-monitoring collector")

		caSecret := &corev1.Secret{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: tls.CASecretName, Namespace: testOperatorNamespace}, caSecret))
		assert.Equal(t, caSecret.Data[tls.CAKey], secret.Data[tls.CAKey])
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

	t.Run("tls off removes the server certificate", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		c := fake.NewClient(&corev1.Secret{Name: secretKey.Name, Namespace: secretKey.Namespace})
		r := &Reconciler{Client: c}
		s := newTestScope(pm)
		s.DynaKube.Spec.TLS.Mode = dynakube.TLSModeOff

		require.NoError(t, r.reconcileTLSSecret(t.Context(), s))
		require.NoError(t, c.Get(t.Context(), secretKey, &corev1.Secret{}), "kept until the StatefulSet no longer mounts it")

		require.NoError(t, r.cleanupTLSSecret(t.Context(), s))
		assert.True(t, k8serrors.IsNotFound(c.Get(t.Context(), secretKey, &corev1.Secret{})))

		require.NoError(t, r.cleanupTLSSecret(t.Context(), s), "an absent secret is not an error")

		assert.NotContains(t, mountNames(buildVolumeMounts(s)), consts.OTelTLSVolumeName)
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
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace}, svc))

		helpers.AssertGolden(t, filepath.Join("testdata", "service.yaml"), svc)
	})

	t.Run("merge labels", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		s := newTestScope(pm)
		existing := &corev1.Service{
			Name:      s.Spec.GetStatefulSetName(),
			Namespace: pm.Namespace,
			Labels:    map[string]string{"custom": "value", k8slabel.AppInstanceLabel: "override"}}
		c := fake.NewClient(existing)
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileService(t.Context(), s))

		svc := &corev1.Service{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace}, svc))
		assert.Equal(t, "value", svc.Labels["custom"])
		assert.Equal(t, pm.Name, svc.Labels[k8slabel.AppInstanceLabel])
	})

	t.Run("propagate error", func(t *testing.T) {
		expectErr := errors.New("boom")
		err := (&Reconciler{Client: createErrorClient(expectErr)}).reconcileService(t.Context(), newTestScope(newTestPM("pm", "dynatrace")))
		require.ErrorIs(t, err, expectErr)
	})
}

func createErrorClient(createErr error) client.Client {
	return fake.NewClientWithInterceptors(interceptor.Funcs{
		Create: func(ctx context.Context, clt client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			return createErr
		},
	})
}

func TestMutateStatefulSetKeepsExistingTemplateMetadata(t *testing.T) {
	obj := &appsv1.StatefulSet{}
	obj.Spec.Template.Annotations = map[string]string{"kubectl.kubernetes.io/restartedAt": "now"}
	obj.Spec.Template.Labels = map[string]string{"user": "label"}

	s := newTestScope(newTestPM("pm", "dynatrace"))
	s.Spec.Annotations = map[string]string{"from": "spec"}
	s.Spec.Labels = map[string]string{"spec": "label"}

	mutateStatefulSet(obj, s)

	assert.Equal(t, "now", obj.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"])
	assert.Equal(t, "spec", obj.Spec.Template.Annotations["from"])
	assert.Equal(t, "label", obj.Spec.Template.Labels["user"])
	assert.Equal(t, "label", obj.Spec.Template.Labels["spec"])
}

func TestMutateStatefulSetCustomEnvVolumes(t *testing.T) {
	newScope := func(spec func(*prometheusmonitoring.PodSpec)) *reconcileScope {
		s := newTestScope(newTestPM("pm", "dynatrace"))
		spec(&s.Spec.PodSpec)

		return s
	}

	t.Run("empty -> only operator-generated entries", func(t *testing.T) {
		obj := &appsv1.StatefulSet{}
		require.NoError(t, mutateStatefulSet(obj, newScope(func(*prometheusmonitoring.PodSpec) {})))

		container := obj.Spec.Template.Spec.Containers[0]
		require.NotEmpty(t, container.Env)
		require.NotEmpty(t, container.VolumeMounts)
		require.NotEmpty(t, obj.Spec.Template.Spec.Volumes)
		assert.NotContains(t, envNames(container.Env), "CUSTOM")
		assert.NotContains(t, mountNames(container.VolumeMounts), "custom")
	})

	t.Run("custom entries are appended", func(t *testing.T) {
		obj := &appsv1.StatefulSet{}
		s := newScope(func(p *prometheusmonitoring.PodSpec) {
			p.Env = []corev1.EnvVar{{Name: "CUSTOM", Value: "1"}}
			p.Volumes = apitypes.Volumes{{Name: "custom", AllowedVolumeSource: apitypes.AllowedVolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}}
			p.VolumeMounts = []corev1.VolumeMount{{Name: "custom", MountPath: "/custom"}}
		})
		require.NoError(t, mutateStatefulSet(obj, s))

		container := obj.Spec.Template.Spec.Containers[0]
		assert.Equal(t, "CUSTOM", container.Env[len(container.Env)-1].Name)
		assert.Equal(t, "custom", container.VolumeMounts[len(container.VolumeMounts)-1].Name)
		assert.Equal(t, "custom", obj.Spec.Template.Spec.Volumes[len(obj.Spec.Template.Spec.Volumes)-1].Name)
	})

	t.Run("custom env var with an operator-generated name is appended last", func(t *testing.T) {
		base := &appsv1.StatefulSet{}
		require.NoError(t, mutateStatefulSet(base, newScope(func(*prometheusmonitoring.PodSpec) {})))
		baseEnv := base.Spec.Template.Spec.Containers[0].Env

		obj := &appsv1.StatefulSet{}
		s := newScope(func(p *prometheusmonitoring.PodSpec) {
			p.Env = []corev1.EnvVar{{Name: baseEnv[0].Name, Value: "override"}}
		})
		require.NoError(t, mutateStatefulSet(obj, s))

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
		obj := &appsv1.StatefulSet{}
		require.NoError(t, mutateStatefulSet(obj, s))
		first := obj.DeepCopy()

		require.NoError(t, mutateStatefulSet(obj, s))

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

func TestNoProxyEnvVar(t *testing.T) {
	t.Run("proxy enabled", func(t *testing.T) {
		// enable AG and make sure that "dynakube-activegate.dynatrace" is not on the NO_PROXY list
		dk := &dynakube.DynaKube{
			Name:      "dynakube",
			Namespace: "dynatrace",
			Spec: dynakube.DynaKubeSpec{
				ActiveGate: activegate.Spec{
					Capabilities: []activegate.CapabilityDisplayName{activegate.RoutingCapability.DisplayName},
				},
				Proxy: &apitypes.ValueSource{
					Value: "http://proxy:8080",
				},
			},
			Status: dynakube.DynaKubeStatus{
				KubernetesClusterName: "my-cluster",
			},
		}

		rs := &reconcileScope{
			Spec: &prometheusmonitoring.Gateway{
				GatewaySpec: &prometheusmonitoring.GatewaySpec{
					Resources: corev1.ResourceRequirements{},
				},
			},
			DynaKube: dk,
		}

		envVars := buildEnv(rs)
		noProxy := k8senv.Find(envVars, "NO_PROXY")
		require.NotNil(t, noProxy)
		assert.Equal(t, "$(KUBERNETES_SERVICE_HOST),kubernetes.default", noProxy.Value)
	})

	t.Run("proxy enabled with self-monitoring", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name:      "dynakube",
			Namespace: "dynatrace",
			Spec: dynakube.DynaKubeSpec{
				Proxy:          &apitypes.ValueSource{Value: "http://proxy:8080"},
				SelfMonitoring: &dynakube.SelfMonitoringSpec{},
			},
		}

		rs := &reconcileScope{
			Spec: &prometheusmonitoring.Gateway{
				GatewaySpec: &prometheusmonitoring.GatewaySpec{},
			},
			DynaKube: dk,
		}

		envVars := buildEnv(rs)
		noProxy := k8senv.Find(envVars, "NO_PROXY")
		require.NotNil(t, noProxy)
		assert.Contains(t, strings.Split(noProxy.Value, ","), "dynakube-self-monitoring")
	})

	t.Run("proxy disabled", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Status: dynakube.DynaKubeStatus{
				KubernetesClusterName: "my-cluster",
			},
		}

		rs := &reconcileScope{
			Spec: &prometheusmonitoring.Gateway{
				GatewaySpec: &prometheusmonitoring.GatewaySpec{
					Resources: corev1.ResourceRequirements{},
				},
			},
			DynaKube: dk,
		}

		envVars := buildEnv(rs)
		noProxy := k8senv.Find(envVars, "NO_PROXY")
		require.Nil(t, noProxy)
	})

	t.Run("proxy enabled with no-proxy ff", func(t *testing.T) {
		const (
			host1 = "host1"
			host2 = "host2:8443"
		)
		dk := &dynakube.DynaKube{
			Annotations: map[string]string{
				// check if spaces are removed
				exp.NoProxyKey: host1 + " , " + host2,
			},
			Spec: dynakube.DynaKubeSpec{
				Proxy: &apitypes.ValueSource{
					Value: "http://proxy:8080",
				},
			},
			Status: dynakube.DynaKubeStatus{
				KubernetesClusterName: "my-cluster",
			},
		}

		rs := &reconcileScope{
			Spec: &prometheusmonitoring.Gateway{
				GatewaySpec: &prometheusmonitoring.GatewaySpec{
					Resources: corev1.ResourceRequirements{},
				},
			},
			DynaKube: dk,
		}

		envVars := buildEnv(rs)
		noProxy := k8senv.Find(envVars, "NO_PROXY")
		require.NotNil(t, noProxy)
		assert.Equal(t, "$(KUBERNETES_SERVICE_HOST),kubernetes.default,"+host1+","+host2, noProxy.Value)
	})
}

func TestProxyHashAnnotation(t *testing.T) {
	newScope := func(hash string) *reconcileScope {
		dk := newTestDynaKube()
		dk.Spec.Proxy = &apitypes.ValueSource{ValueFrom: "proxy-secret"}
		dk.Status.ProxyURLHash = hash

		return newTestScopeWithDynaKube(newTestPM("pm", dk.Namespace), dk)
	}

	t.Run("annotation follows the status hash", func(t *testing.T) {
		sts := &appsv1.StatefulSet{}
		require.NoError(t, mutateStatefulSet(sts, newScope("hash-a")))
		assert.Equal(t, "hash-a", sts.Spec.Template.Annotations[proxyHashAnnotation])

		require.NoError(t, mutateStatefulSet(sts, newScope("hash-b")))
		assert.Equal(t, "hash-b", sts.Spec.Template.Annotations[proxyHashAnnotation])
	})

	t.Run("removing the proxy removes the annotation", func(t *testing.T) {
		sts := &appsv1.StatefulSet{}
		s := newScope("hash-a")
		require.NoError(t, mutateStatefulSet(sts, s))
		require.Contains(t, sts.Spec.Template.Annotations, proxyHashAnnotation)

		s.DynaKube.Spec.Proxy = nil
		require.NoError(t, mutateStatefulSet(sts, s))
		assert.NotContains(t, sts.Spec.Template.Annotations, proxyHashAnnotation)
	})
}

func TestCertHashAnnotation(t *testing.T) {
	s := newTestScope(newTestPM("pm", "dynatrace"))
	s.TLSCertHash = "cert-hash"
	sts := &appsv1.StatefulSet{}

	require.NoError(t, mutateStatefulSet(sts, s))
	assert.NotContains(t, sts.Spec.Template.Annotations, tls.CertHashAnnotation, "without self-monitoring a re-issued certificate is reloaded, no restart needed")

	s.DynaKube.Spec.SelfMonitoring = &dynakube.SelfMonitoringSpec{}

	require.NoError(t, mutateStatefulSet(sts, s))
	assert.Equal(t, "cert-hash", sts.Spec.Template.Annotations[tls.CertHashAnnotation], "the telemetry exporter loads the client certificate only at startup")

	s.DynaKube.Spec.TLS.Mode = dynakube.TLSModeOff

	require.NoError(t, mutateStatefulSet(sts, s))
	assert.NotContains(t, sts.Spec.Template.Annotations, tls.CertHashAnnotation, "the annotation is merged, so it has to be removed explicitly")
}

func TestSelfMonitoringTLS(t *testing.T) {
	dk := &dynakube.DynaKube{Name: "dk", Spec: dynakube.DynaKubeSpec{SelfMonitoring: &dynakube.SelfMonitoringSpec{}}}

	data := buildGatewayConfigData(dk)
	assert.Equal(t, "https://dk-self-monitoring:4318", data.SelfMonitoringEndpoint)
	assert.Equal(t, "/tls/auto/tls.crt", data.SelfMonitoringTLS.CertFile)

	dk.Spec.TLS.Mode = dynakube.TLSModeOff

	data = buildGatewayConfigData(dk)
	assert.Equal(t, "http://dk-self-monitoring:4318", data.SelfMonitoringEndpoint)
	assert.Empty(t, data.SelfMonitoringTLS)
}
