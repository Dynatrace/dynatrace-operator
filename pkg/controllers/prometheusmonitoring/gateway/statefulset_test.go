// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/image"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	"github.com/Dynatrace/dynatrace-operator/test/helpers"
	imagemock "github.com/Dynatrace/dynatrace-operator/test/mocks/pkg/clients/dynatrace/image"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func newTestDynaKube() *dynakube.DynaKube {
	return &dynakube.DynaKube{Name: "dk", Namespace: "dynatrace"}
}

func TestReconcileStatefulSet(t *testing.T) {
	t.Run("no imageRef set and fleet resolve fails with missing image", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		s := newTestScopeWithDynaKube(pm, newTestDynaKube())
		imageClient := imagemock.NewClient(t)
		imageClient.EXPECT().GetComponentLatestInfo(mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("no image found"))
		s.ImageClient = imageClient
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		err := r.reconcileStatefulset(t.Context(), s)

		require.Error(t, err)
		assert.Nil(t, s.StatefulSet)

		getErr := c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace}, &appsv1.StatefulSet{})
		assert.True(t, k8serrors.IsNotFound(getErr))
	})

	t.Run("resolves image from fleet API when no imageRef set", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		s := newTestScopeWithDynaKube(pm, newTestDynaKube())
		imageClient := imagemock.NewClient(t)
		imageClient.EXPECT().GetComponentLatestInfo(mock.Anything, image.Gateway, "").Return(&image.Info{URI: "registry.example.com/fleet-gateway:latest"}, nil)
		s.ImageClient = imageClient
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileStatefulset(t.Context(), s))
		require.NotNil(t, s.StatefulSet)

		sts := &appsv1.StatefulSet{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace}, sts))
		assert.Equal(t, "registry.example.com/fleet-gateway:latest", sts.Spec.Template.Spec.Containers[0].Image)
		assert.Equal(t, "registry.example.com/fleet-gateway:latest", pm.Status.Gateway.ResolvedImage)
	})

	t.Run("resolves image from fleet API with publicRegistryOverride", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.PublicRegistryOverride = "custom.registry.example.com"
		s := newTestScopeWithDynaKube(pm, newTestDynaKube())
		imageClient := imagemock.NewClient(t)
		imageClient.EXPECT().GetComponentLatestInfo(mock.Anything, image.Gateway, "custom.registry.example.com").Return(&image.Info{URI: "custom.registry.example.com/fleet-gateway:latest"}, nil)
		s.ImageClient = imageClient
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileStatefulset(t.Context(), s))
		require.NotNil(t, s.StatefulSet)

		sts := &appsv1.StatefulSet{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace}, sts))
		assert.Equal(t, "custom.registry.example.com/fleet-gateway:latest", sts.Spec.Template.Spec.Containers[0].Image)
		assert.Equal(t, "custom.registry.example.com/fleet-gateway:latest", pm.Status.Gateway.ResolvedImage)
	})

	t.Run("apply spec", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Gateway.Image = "registry.example.com/gateway:1.2.3"
		pm.Spec.Gateway.ImagePullPolicy = corev1.PullAlways
		pm.Spec.Gateway.Replicas = new(int32(3))
		pm.Spec.Gateway.NodeSelector = map[string]string{"disk": "ssd"}
		pm.Spec.Gateway.PriorityClassName = "high-priority"
		pm.Spec.Gateway.Tolerations = []corev1.Toleration{{Key: "k", Operator: corev1.TolerationOpExists}}
		pm.Spec.Gateway.Annotations = map[string]string{"custom": "annotation"}
		pm.Spec.Gateway.Labels = map[string]string{"custom": "label"}
		pm.Spec.Gateway.Resources = corev1.ResourceRequirements{
			Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("500Mi")},
		}
		pm.Spec.Gateway.UpdateStrategy = appsv1.StatefulSetUpdateStrategy{
			RollingUpdate: &appsv1.RollingUpdateStatefulSetStrategy{Partition: new(int32(1))},
		}
		s := newTestScopeWithDynaKube(pm, newTestDynaKube())
		s.ConfigMapHash = "deadbeef"
		s.TLSCertHash = "cafe"
		s.DynaKube.Spec.SelfMonitoring = &dynakube.SelfMonitoringSpec{}
		s.DynaKube.Status.KubernetesClusterName = "prometheus"
		c := fake.NewClient()
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileStatefulset(t.Context(), s))
		require.NotNil(t, s.StatefulSet)

		sts := &appsv1.StatefulSet{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace}, sts))

		helpers.AssertGolden(t, filepath.Join("testdata", "statefulset.yaml"), sts)
	})

	t.Run("preserve existing replicas", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Gateway.Image = "img:1"
		s := newTestScopeWithDynaKube(pm, newTestDynaKube())
		existing := &appsv1.StatefulSet{
			Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace,
			Spec: appsv1.StatefulSetSpec{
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

		require.NoError(t, r.reconcileStatefulset(t.Context(), s))

		sts := &appsv1.StatefulSet{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace}, sts))
		assert.Equal(t, new(int32(5)), sts.Spec.Replicas)
		assert.Zero(t, deletes)
	})

	t.Run("recreate on selector change", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Gateway.Image = "img:1"
		s := newTestScopeWithDynaKube(pm, newTestDynaKube())
		existing := &appsv1.StatefulSet{
			Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace,
			Spec: appsv1.StatefulSetSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "old"}}},
		}
		var deletes int
		c := fake.NewClientWithInterceptors(interceptor.Funcs{
			Delete: func(ctx context.Context, client client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				deletes++

				return client.Delete(ctx, obj, opts...)
			},
		}, existing)
		r := &Reconciler{Client: c}

		require.NoError(t, r.reconcileStatefulset(t.Context(), s))
		assert.Equal(t, 1, deletes)

		sts := &appsv1.StatefulSet{}
		require.NoError(t, c.Get(t.Context(), client.ObjectKey{Name: s.Spec.GetStatefulSetName(), Namespace: pm.Namespace}, sts))
		assert.Equal(t, s.AppLabels.AsSelector(), sts.Spec.Selector.MatchLabels)
	})

	t.Run("propagate error", func(t *testing.T) {
		pm := newTestPM("pm", "dynatrace")
		pm.Spec.Gateway.Image = "img:1"
		expectErr := errors.New("boom")
		r := &Reconciler{Client: createErrorClient(expectErr)}

		err := r.reconcileStatefulset(t.Context(), newTestScopeWithDynaKube(pm, newTestDynaKube()))

		require.ErrorIs(t, err, expectErr)
	})
}

func TestImagePullSecrets(t *testing.T) {
	t.Setenv(k8senv.DTOperatorPullSecretEnvName, "")

	t.Run("no pull secrets when the DynaKube has no custom pull secret", func(t *testing.T) {
		sts := &appsv1.StatefulSet{}

		require.NoError(t, mutateStatefulSet(sts, newTestScopeWithDynaKube(newTestPM("pm", "dynatrace"), newTestDynaKube())))

		assert.Empty(t, sts.Spec.Template.Spec.ImagePullSecrets)
	})

	t.Run("custom pull secret, no tenant registry pull secret", func(t *testing.T) {
		dk := newTestDynaKube()
		dk.Spec.CustomPullSecret = "custom-pull-secret"
		sts := &appsv1.StatefulSet{}

		require.NoError(t, mutateStatefulSet(sts, newTestScopeWithDynaKube(newTestPM("pm", "dynatrace"), dk)))

		assert.Equal(t, []corev1.LocalObjectReference{{Name: dk.Spec.CustomPullSecret}}, sts.Spec.Template.Spec.ImagePullSecrets)

		// tenant pull secret not needed for the Prometheus components
		assert.NotContains(t, sts.Spec.Template.Spec.ImagePullSecrets, corev1.LocalObjectReference{Name: dk.TenantRegistryPullSecretName()})
	})
}
