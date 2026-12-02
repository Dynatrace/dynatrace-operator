// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package gateway_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/image"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/prometheusmonitoring/gateway"
	operatortls "github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"
	"github.com/Dynatrace/dynatrace-operator/test/integrationtests"
	imagemock "github.com/Dynatrace/dynatrace-operator/test/mocks/pkg/clients/dynatrace/image"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// Integration tests for the gateway reconciler against a real API server. Drive one PrometheusMonitoring through
// ordered, state-sharing phases and call only the public Reconcile method. Assertions stay high-level (existence,
// absence, resourceVersion change) — exact resource shape and defaulting/label-merge branch logic are covered by the
// unit test and its golden files.

const (
	integrationNamespace    = "dynatrace"
	integrationPMName       = "lifecycle"
	integrationDynaKubeName = "dk"
	integrationImage        = "registry.example.com/gateway:1.2.3"
)

type lifecycleDeps struct {
	clt         client.Client
	reconciler  *gateway.Reconciler
	pm          *prometheusmonitoring.PrometheusMonitoring
	dk          *dynakube.DynaKube
	imageClient image.Client
}

// TestReconcileLifecycle walks the phases in order: missing image -> provision -> stabilize -> update.
func TestReconcileLifecycle(t *testing.T) {
	clt := integrationtests.SetupTestEnvironment(t)
	integrationtests.CreateNamespace(t, clt, integrationNamespace)

	// The gateway's server certificate is signed by the operator root CA, which the Operator creates at startup.
	_, err := operatortls.NewController(clt, integrationNamespace).Reconcile(t.Context(), reconcile.Request{})
	require.NoError(t, err)

	pm := &prometheusmonitoring.PrometheusMonitoring{
		Name: integrationPMName, Namespace: integrationNamespace,
		Spec: prometheusmonitoring.PrometheusMonitoringSpec{DynaKubeName: integrationDynaKubeName},
	}
	integrationtests.CreateKubernetesObject(t, clt, pm)

	// The fleet image API isn't reachable here; only the missing-image phase (no .spec.gateway.image
	// set) actually calls it, and it's expected to fail there.
	imageClient := imagemock.NewClient(t)
	imageClient.EXPECT().GetComponentLatestInfo(mock.Anything, mock.Anything, mock.Anything).
		Return(nil, errors.New("fleet image API unavailable")).Maybe()

	deps := &lifecycleDeps{
		clt:        clt,
		reconciler: &gateway.Reconciler{Client: clt, OperatorNamespace: integrationNamespace},
		pm:         pm,
		// A custom pull secret is set so imagePullSecrets is a non-empty value, letting the
		// stabilize phase prove it reconciles without spurious Update calls.
		dk: &dynakube.DynaKube{
			Name: integrationDynaKubeName, Namespace: integrationNamespace,
			Spec: dynakube.DynaKubeSpec{CustomPullSecret: "custom-pull-secret"},
		},
		imageClient: imageClient,
	}

	t.Run("missing-image", func(t *testing.T) { runMissingImagePhase(t, deps) })
	t.Run("provision", func(t *testing.T) { runProvisionPhase(t, deps) })
	t.Run("stabilize", func(t *testing.T) { runStabilizePhase(t, deps) })
	t.Run("update", func(t *testing.T) { runUpdatePhase(t, deps) })
	t.Run("tls-off", func(t *testing.T) { runTLSOffPhase(t, deps) })
}

// runMissingImagePhase reconciles before an image is configured. The ConfigMap has no image dependency and is created;
// the StatefulSet and Service are never attempted because the reconcile loop breaks on the first error.
func runMissingImagePhase(t *testing.T, deps *lifecycleDeps) {
	t.Helper()

	require.Error(t, deps.reconciler.Reconcile(t.Context(), deps.pm, deps.dk, deps.imageClient))

	getConfigMap(t, deps)
	assertStatefulSetAbsent(t, deps)
	assertServiceAbsent(t, deps)
}

// runProvisionPhase sets an image and reconciles. All three resources must now exist, owned by the PrometheusMonitoring.
func runProvisionPhase(t *testing.T, deps *lifecycleDeps) {
	t.Helper()

	deps.pm.Spec.Gateway.Image = integrationImage
	// Only rollingUpdate is set, no type: the apiserver defaults the type to RollingUpdate on its own.
	deps.pm.Spec.Gateway.UpdateStrategy = appsv1.StatefulSetUpdateStrategy{
		RollingUpdate: &appsv1.RollingUpdateStatefulSetStrategy{Partition: new(int32(1))},
	}
	require.NoError(t, deps.reconciler.Reconcile(t.Context(), deps.pm, deps.dk, deps.imageClient))

	cm := getConfigMap(t, deps)
	sts := getStatefulSet(t, deps)
	svc := getService(t, deps)
	secret := getTLSSecret(t, deps)

	assert.True(t, metav1.IsControlledBy(cm, deps.pm))
	assert.True(t, metav1.IsControlledBy(sts, deps.pm))
	assert.True(t, metav1.IsControlledBy(svc, deps.pm))
	assert.True(t, metav1.IsControlledBy(secret, deps.pm))

	require.Len(t, sts.Spec.Template.Spec.Containers, 1)
	assert.Equal(t, integrationImage, sts.Spec.Template.Spec.Containers[0].Image)

	// MaxUnavailable isn't asserted: whether the apiserver defaults it depends on the
	// MaxUnavailableStatefulSet feature gate.
	assert.Equal(t, appsv1.RollingUpdateStatefulSetStrategyType, sts.Spec.UpdateStrategy.Type)
	require.NotNil(t, sts.Spec.UpdateStrategy.RollingUpdate)
	assert.Equal(t, new(int32(1)), sts.Spec.UpdateStrategy.RollingUpdate.Partition)
}

// runStabilizePhase reconciles repeatedly with unchanged input. None of the three resources may be rewritten.
// resourceVersion staying constant isn't enough to prove that on its own: the API server re-defaults an incoming object
// before comparing it to storage, so a reconcile that sends a stale, non-defaulted object still triggers a real Update
// call that gets silently no-op'ed server-side, leaving resourceVersion unchanged. The updateCallCounter catches that
// case by counting the actual client-side Update calls instead.
func runStabilizePhase(t *testing.T, deps *lifecycleDeps) {
	t.Helper()

	cmRV := getConfigMap(t, deps).ResourceVersion
	stsRV := getStatefulSet(t, deps).ResourceVersion
	svcRV := getService(t, deps).ResourceVersion
	secretRV := getTLSSecret(t, deps).ResourceVersion

	counting := &updateCallCounter{Client: deps.clt}
	reconciler := &gateway.Reconciler{Client: counting, OperatorNamespace: deps.reconciler.OperatorNamespace}

	for range 3 {
		require.NoError(t, reconciler.Reconcile(t.Context(), deps.pm, deps.dk, deps.imageClient))

		assert.Equal(t, cmRV, getConfigMap(t, deps).ResourceVersion)
		assert.Equal(t, stsRV, getStatefulSet(t, deps).ResourceVersion)
		assert.Equal(t, svcRV, getService(t, deps).ResourceVersion)
		assert.Equal(t, secretRV, getTLSSecret(t, deps).ResourceVersion)
	}

	assert.Zero(t, counting.updateCalls)
}

// updateCallCounter wraps a client.Client to count Update calls issued through it.
type updateCallCounter struct {
	client.Client
	updateCalls int
}

func (c *updateCallCounter) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	c.updateCalls++

	return c.Client.Update(ctx, obj, opts...)
}

func runUpdatePhase(t *testing.T, deps *lifecycleDeps) {
	t.Helper()

	// A ConfigMap content change carries into the StatefulSet through the pod template's config-hash annotation;
	// the Service has no such dependency.
	t.Run("configmap change ripples into the statefulset, service untouched", func(t *testing.T) {
		cmRV := getConfigMap(t, deps).ResourceVersion
		stsRV := getStatefulSet(t, deps).ResourceVersion
		svcRV := getService(t, deps).ResourceVersion

		deps.dk.Spec.APIURL = "https://changed.example.com/api"
		require.NoError(t, deps.reconciler.Reconcile(t.Context(), deps.pm, deps.dk, deps.imageClient))

		assert.NotEqual(t, cmRV, getConfigMap(t, deps).ResourceVersion)
		assert.NotEqual(t, stsRV, getStatefulSet(t, deps).ResourceVersion)
		assert.Equal(t, svcRV, getService(t, deps).ResourceVersion)
	})

	// A StatefulSet-only field must not touch the ConfigMap or the Service.
	t.Run("replicas change only touches the statefulset", func(t *testing.T) {
		cmRV := getConfigMap(t, deps).ResourceVersion
		stsRV := getStatefulSet(t, deps).ResourceVersion
		svcRV := getService(t, deps).ResourceVersion

		deps.pm.Spec.Gateway.Replicas = new(int32(2))
		require.NoError(t, deps.reconciler.Reconcile(t.Context(), deps.pm, deps.dk, deps.imageClient))

		assert.Equal(t, cmRV, getConfigMap(t, deps).ResourceVersion)
		assert.NotEqual(t, stsRV, getStatefulSet(t, deps).ResourceVersion)
		assert.Equal(t, svcRV, getService(t, deps).ResourceVersion)
	})
}

func runTLSOffPhase(t *testing.T, deps *lifecycleDeps) {
	t.Helper()

	deps.dk.Spec.TLS.Mode = dynakube.TLSModeOff
	require.NoError(t, deps.reconciler.Reconcile(t.Context(), deps.pm, deps.dk, deps.imageClient))

	err := deps.clt.Get(t.Context(), tlsSecretKey(deps.pm), &corev1.Secret{})
	assert.True(t, k8serrors.IsNotFound(err))

	for _, volume := range getStatefulSet(t, deps).Spec.Template.Spec.Volumes {
		assert.NotEqual(t, prometheusmonitoring.TLSVolumeName, volume.Name)
	}
}

func gatewayKey(pm *prometheusmonitoring.PrometheusMonitoring) client.ObjectKey {
	return client.ObjectKey{Name: pm.Gateway().GetStatefulSetName(), Namespace: pm.Namespace}
}

func tlsSecretKey(pm *prometheusmonitoring.PrometheusMonitoring) client.ObjectKey {
	return client.ObjectKey{Name: pm.Gateway().GetTLSSecretName(), Namespace: pm.Namespace}
}

func getTLSSecret(t *testing.T, deps *lifecycleDeps) *corev1.Secret {
	t.Helper()

	secret := &corev1.Secret{}
	require.NoError(t, deps.clt.Get(t.Context(), tlsSecretKey(deps.pm), secret))

	return secret
}

func getConfigMap(t *testing.T, deps *lifecycleDeps) *corev1.ConfigMap {
	t.Helper()

	cm := &corev1.ConfigMap{}
	require.NoError(t, deps.clt.Get(t.Context(), gatewayKey(deps.pm), cm))

	return cm
}

func getStatefulSet(t *testing.T, deps *lifecycleDeps) *appsv1.StatefulSet {
	t.Helper()

	sts := &appsv1.StatefulSet{}
	require.NoError(t, deps.clt.Get(t.Context(), gatewayKey(deps.pm), sts))

	return sts
}

func getService(t *testing.T, deps *lifecycleDeps) *corev1.Service {
	t.Helper()

	svc := &corev1.Service{}
	require.NoError(t, deps.clt.Get(t.Context(), gatewayKey(deps.pm), svc))

	return svc
}

func assertStatefulSetAbsent(t *testing.T, deps *lifecycleDeps) {
	t.Helper()

	err := deps.clt.Get(t.Context(), gatewayKey(deps.pm), &appsv1.StatefulSet{})
	assert.True(t, k8serrors.IsNotFound(err))
}

func assertServiceAbsent(t *testing.T, deps *lifecycleDeps) {
	t.Helper()

	err := deps.clt.Get(t.Context(), gatewayKey(deps.pm), &corev1.Service{})
	assert.True(t, k8serrors.IsNotFound(err))
}
