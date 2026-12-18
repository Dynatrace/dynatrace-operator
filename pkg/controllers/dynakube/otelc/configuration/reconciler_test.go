// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package configuration

import (
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/telemetryingest"
	"github.com/Dynatrace/dynatrace-operator/pkg/otelcfg"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/hasher"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sconditions"
	"github.com/Dynatrace/dynatrace-operator/test/helpers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const (
	testDynakubeName  = "dynakube"
	testNamespaceName = "dynatrace"
)

func getTestDynakube(telemetryIngestSpec *telemetryingest.Spec) *dynakube.DynaKube {
	return &dynakube.DynaKube{
		Name:      testDynakubeName,
		Namespace: testNamespaceName,
		UID:       "dk-uid",
		Spec: dynakube.DynaKubeSpec{
			TelemetryIngest: telemetryIngestSpec,
		},
		Status: dynakube.DynaKubeStatus{},
	}
}

func TestReconcile(t *testing.T) {
	assertCondition := func(t *testing.T, dk *dynakube.DynaKube) {
		require.Len(t, dk.Status.Conditions, 1)
		assert.Equal(t, conditionType, dk.Status.Conditions[0].Type)
		assert.Equal(t, k8sconditions.ConfigMapCreatedOrUpdatedReason, dk.Status.Conditions[0].Reason)
		assert.Equal(t, metav1.ConditionTrue, dk.Status.Conditions[0].Status)
	}

	// the hash changes with every change of the config, which the golden already covers
	removeHash := func(cm *corev1.ConfigMap) {
		delete(cm.Annotations, hasher.AnnotationHash)
	}

	t.Run("without resource attributes", func(t *testing.T) {
		k8sClient := fake.NewFakeClient()
		dk := getTestDynakube(&telemetryingest.Spec{})
		err := NewReconciler(k8sClient, k8sClient).Reconcile(t.Context(), dk)
		require.NoError(t, err)

		assertCondition(t, dk)

		cm := &corev1.ConfigMap{}
		err = k8sClient.Get(t.Context(), client.ObjectKey{Name: GetConfigMapName(dk.Name), Namespace: dk.Namespace}, cm)
		require.NoError(t, err)

		helpers.AssertGolden(t, "testdata/configmap.yaml", cm, removeHash)
	})

	t.Run("with deprecated dt.kubernetes attributes", func(t *testing.T) {
		k8sClient := fake.NewFakeClient()
		dk := getTestDynakube(&telemetryingest.Spec{})
		dk.Annotations = map[string]string{exp.EnrichmentEnableAttributesDTKubernetes: "true"}
		err := NewReconciler(k8sClient, k8sClient).Reconcile(t.Context(), dk)
		require.NoError(t, err)

		assertCondition(t, dk)

		cm := &corev1.ConfigMap{}
		err = k8sClient.Get(t.Context(), client.ObjectKey{Name: GetConfigMapName(dk.Name), Namespace: dk.Namespace}, cm)
		require.NoError(t, err)

		helpers.AssertGolden(t, "testdata/configmap_with_deprecated_attributes.yaml", cm, removeHash)
	})

	t.Run("with resource attributes", func(t *testing.T) {
		k8sClient := fake.NewFakeClient()
		dk := getTestDynakube(&telemetryingest.Spec{})
		dk.Spec.ResourceAttributes = map[string]string{"team": "shopping-cart"}
		err := NewReconciler(k8sClient, k8sClient).Reconcile(t.Context(), dk)
		require.NoError(t, err)

		assertCondition(t, dk)

		cm := &corev1.ConfigMap{}
		err = k8sClient.Get(t.Context(), client.ObjectKey{Name: GetConfigMapName(dk.Name), Namespace: dk.Namespace}, cm)
		require.NoError(t, err)

		helpers.AssertGolden(t, "testdata/configmap_with_resource_attributes.yaml", cm, removeHash)
	})

	for _, protocol := range otelcfg.RegisteredProtocols {
		t.Run("only protocol "+string(protocol), func(t *testing.T) {
			k8sClient := fake.NewFakeClient()
			dk := getTestDynakube(&telemetryingest.Spec{Protocols: []otelcfg.Protocol{protocol}})
			err := NewReconciler(k8sClient, k8sClient).Reconcile(t.Context(), dk)
			require.NoError(t, err)

			assertCondition(t, dk)

			cm := &corev1.ConfigMap{}
			err = k8sClient.Get(t.Context(), client.ObjectKey{Name: GetConfigMapName(dk.Name), Namespace: dk.Namespace}, cm)
			require.NoError(t, err)

			helpers.AssertGolden(t, "testdata/configmap_protocol_"+string(protocol)+".yaml", cm, removeHash)
		})
	}
}

func TestBuildResourceStatements(t *testing.T) {
	const entityStatement = `set(attributes["dt.entity.kubernetes_cluster"], "${env:DT_ENTITY_KUBERNETES_CLUSTER}")`

	t.Run("dt.entity.kubernetes_cluster is set without platform token", func(t *testing.T) {
		dk := getTestDynakube(&telemetryingest.Spec{})

		assert.Contains(t, buildResourceStatements(dk), entityStatement)
	})

	t.Run("dt.entity.kubernetes_cluster is not set with platform token", func(t *testing.T) {
		dk := getTestDynakube(&telemetryingest.Spec{})
		dk.Status.APIToken.Platform = new(true)

		statements := buildResourceStatements(dk)
		assert.NotContains(t, statements, entityStatement)
		assert.Contains(t, statements, otelcfg.SetAttrFromEnvIfAbsent("k8s.cluster.uid", "K8S_CLUSTER_UID"))
		assert.Contains(t, statements, otelcfg.SetAttrFromEnvIfAbsent("k8s.cluster.name", "K8S_CLUSTER_NAME"))
	})
}
