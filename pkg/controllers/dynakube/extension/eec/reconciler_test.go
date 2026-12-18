// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package eec

import (
	"context"
	"strconv"
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/activegate"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/extensions"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/status"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/types"
	dtimage "github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/image"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	eecConsts "github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/extension/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/hasher"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8saffinity"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sconditions"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8stopology"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/version"
	maputils "github.com/Dynatrace/dynatrace-operator/pkg/util/map"
	imageclientmock "github.com/Dynatrace/dynatrace-operator/test/mocks/pkg/clients/dynatrace/image"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	testDynakubeName              = "dynakube"
	testNamespaceName             = "dynatrace"
	testEECPullSecret             = "eec-pull-secret"
	testEECImageRepository        = "repo/dynatrace-eec"
	testEECImageTag               = "1.289.0"
	testTenantUUID                = "abc12345"
	testKubeSystemUUID            = "12345"
	testKubernetesClusterName     = "test-cluster"
	testCustomConfigConfigMapName = "eec-custom-config"
)

func getTestDynakube() *dynakube.DynaKube {
	return &dynakube.DynaKube{
		Name:        testDynakubeName,
		Namespace:   testNamespaceName,
		Annotations: map[string]string{},
		Spec: dynakube.DynaKubeSpec{
			Extensions: &extensions.Spec{Databases: []extensions.DatabaseSpec{{ID: "test"}}},
			Templates: dynakube.TemplatesSpec{
				ExtensionExecutionController: extensions.ExecutionControllerSpec{
					ImageRef: types.ImageRef{
						Repository: testEECImageRepository,
						Tag:        testEECImageTag,
					},
				},
			},
		},

		Status: dynakube.DynaKubeStatus{
			ActiveGate: activegate.Status{
				ConnectionInfo: types.ConnectionInfo{
					TenantUUID: testTenantUUID,
				},
				VersionStatus: status.VersionStatus{},
			},
			KubeSystemUUID:        testKubeSystemUUID,
			KubernetesClusterName: testKubernetesClusterName,
		},
	}
}

func getStatefulset(t *testing.T, dk *dynakube.DynaKube) *appsv1.StatefulSet {
	t.Cleanup(version.DisableCacheForTest(123))
	t.Helper()
	mockK8sClient := fake.NewClient(dk)
	mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

	err := NewReconciler(mockK8sClient, mockK8sClient).Reconcile(t.Context(), nil, dk)
	require.NoError(t, err)

	statefulSet := &appsv1.StatefulSet{}
	err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
	require.NoError(t, err)

	return statefulSet
}

func mockTLSSecret(t *testing.T, client client.Client, dk *dynakube.DynaKube) client.Client {
	t.Helper()
	tlsSecret := getTLSSecret(dk.Extensions().GetTLSSecretName(), dk.Namespace, "super-cert", "super-key")

	err := client.Create(t.Context(), tlsSecret)
	require.NoError(t, err)

	return client
}

func getTLSSecret(name string, namespace string, crt string, key string) *corev1.Secret {
	return &corev1.Secret{
		Name:      name,
		Namespace: namespace,
		Data: map[string][]byte{
			corev1.TLSCertKey:       []byte(crt),
			corev1.TLSPrivateKeyKey: []byte(key),
		},
	}
}

func disableAutomaticAGCertificate(dk *dynakube.DynaKube) {
	dk.Annotations[exp.AGTLSCertificateTransferringToOneAgentKey] = "false"
}

func enableLegacyVolumeMounts(dk *dynakube.DynaKube) {
	dk.Annotations[exp.UseEECLegacyMountsKey] = "true"
}

func TestConditions(t *testing.T) {
	t.Cleanup(version.DisableCacheForTest(123))

	t.Run("no kubeSystemUUID", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Status.KubeSystemUUID = ""

		mockK8sClient := fake.NewClient(dk)

		err := NewReconciler(mockK8sClient, mockK8sClient).Reconcile(t.Context(), nil, dk)
		require.Error(t, err)

		statefulSet := &appsv1.StatefulSet{}
		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.Error(t, err)

		assert.True(t, errors.IsNotFound(err))
	})

	t.Run("no tenantUUID", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Status.ActiveGate.ConnectionInfo.TenantUUID = ""

		mockK8sClient := fake.NewClient(dk)

		err := NewReconciler(mockK8sClient, mockK8sClient).Reconcile(t.Context(), nil, dk)
		require.Error(t, err)

		statefulSet := &appsv1.StatefulSet{}
		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.Error(t, err)

		assert.True(t, errors.IsNotFound(err))
	})

	t.Run("extensions are disabled", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Extensions = nil
		k8sconditions.SetStatefulSetCreated(dk.Conditions(), extensionControllerStatefulSetConditionType, dk.Extensions().GetExecutionControllerStatefulsetName())

		mockK8sClient := fake.NewClient(dk)

		err := NewReconciler(mockK8sClient, mockK8sClient).Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)

		statefulSet := &appsv1.StatefulSet{}
		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.Error(t, err)

		assert.True(t, errors.IsNotFound(err))

		assert.Empty(t, dk.Conditions())
	})
}

func TestStatefulsetBase(t *testing.T) {
	t.Run("replicas", func(t *testing.T) {
		statefulSet := getStatefulset(t, getTestDynakube())

		assert.Equal(t, int32(1), *statefulSet.Spec.Replicas)
	})

	t.Run("pod management policy", func(t *testing.T) {
		statefulSet := getStatefulset(t, getTestDynakube())

		assert.Equal(t, appsv1.ParallelPodManagement, statefulSet.Spec.PodManagementPolicy)
	})
}

func TestSecretHashAnnotation(t *testing.T) {
	t.Run("annotation is set with self-signed tls secret", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.TLSRefName = ""
		statefulSet := getStatefulset(t, dk)

		require.Len(t, statefulSet.Spec.Template.Annotations, 1)
		assert.NotEmpty(t, statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash])
		assert.Contains(t, statefulSet.Annotations, hasher.AnnotationHash)
	})
	t.Run("annotation is set with tlsRefName", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.TLSRefName = "dummy-secret"
		statefulSet := getStatefulset(t, dk)

		require.Len(t, statefulSet.Spec.Template.Annotations, 1)
		assert.NotEmpty(t, statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash])
		assert.Contains(t, statefulSet.Annotations, hasher.AnnotationHash)
	})
	t.Run("annotation is updated when TLS Secret gets updated", func(t *testing.T) {
		statefulSet := &appsv1.StatefulSet{}
		dk := getTestDynakube()

		// first reconcile a basic setup - TLS Secret gets created
		mockK8sClient := fake.NewClient(dk)
		mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

		reconciler := NewReconciler(mockK8sClient, mockK8sClient)
		err := reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)

		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		originalSecretHash := statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash]

		// then update the TLS Secret and call reconcile again
		updatedTLSSecret := getTLSSecret(dk.Extensions().GetTLSSecretName(), dk.Namespace, "updated-cert", "updated-key")
		err = mockK8sClient.Update(t.Context(), updatedTLSSecret)
		require.NoError(t, err)

		err = reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)
		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		resultingSecretHash := statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash]

		// original hash and resulting hash should be different, value got updated on reconcile
		assert.NotEqual(t, originalSecretHash, resultingSecretHash)
	})
	t.Run("annotation is updated when ActiveGate server.crt gets updated", func(t *testing.T) {
		statefulSet := &appsv1.StatefulSet{}
		dk := getTestDynakube()
		dk.Spec.ActiveGate.TLSSecretName = "ag-tls"

		agTLSSecret := getTLSSecret(dk.ActiveGate().GetTLSSecretName(), dk.Namespace, "ag-cert", "ag-key")
		agTLSSecret.Data[dynakube.TLSServerCrtDataName] = []byte("ag-server-cert")

		mockK8sClient := fake.NewClient(dk, agTLSSecret)
		mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

		reconciler := NewReconciler(mockK8sClient, mockK8sClient)
		err := reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)

		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		originalHash := statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash]

		updatedAGTLSSecret := getTLSSecret(dk.ActiveGate().GetTLSSecretName(), dk.Namespace, "ag-cert", "ag-key")
		updatedAGTLSSecret.Data[dynakube.TLSServerCrtDataName] = []byte("updated-ag-server-cert")
		err = mockK8sClient.Update(t.Context(), updatedAGTLSSecret)
		require.NoError(t, err)

		err = reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)
		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		assert.NotEqual(t, originalHash, statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash])
	})
	t.Run("annotation is not updated when only unmounted ActiveGate TLS keys get updated", func(t *testing.T) {
		statefulSet := &appsv1.StatefulSet{}
		dk := getTestDynakube()
		dk.Spec.ActiveGate.TLSSecretName = "ag-tls"

		agTLSSecret := getTLSSecret(dk.ActiveGate().GetTLSSecretName(), dk.Namespace, "ag-cert", "ag-key")
		agTLSSecret.Data[dynakube.TLSServerCrtDataName] = []byte("ag-server-cert")

		mockK8sClient := fake.NewClient(dk, agTLSSecret)
		mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

		reconciler := NewReconciler(mockK8sClient, mockK8sClient)
		err := reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)

		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		originalHash := statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash]

		updatedAGTLSSecret := getTLSSecret(dk.ActiveGate().GetTLSSecretName(), dk.Namespace, "updated-ag-cert", "updated-ag-key")
		updatedAGTLSSecret.Data[dynakube.TLSServerCrtDataName] = []byte("ag-server-cert")
		err = mockK8sClient.Update(t.Context(), updatedAGTLSSecret)
		require.NoError(t, err)

		err = reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)
		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		assert.Equal(t, originalHash, statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash])
	})
	t.Run("missing ActiveGate TLS Secret is tolerated and annotation is updated once it is created", func(t *testing.T) {
		statefulSet := &appsv1.StatefulSet{}
		dk := getTestDynakube()
		dk.Spec.ActiveGate.TLSSecretName = "ag-tls"

		mockK8sClient := fake.NewClient(dk)
		mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

		reconciler := NewReconciler(mockK8sClient, mockK8sClient)
		err := reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)

		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		originalHash := statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash]
		require.NotEmpty(t, originalHash)

		agTLSSecret := getTLSSecret(dk.ActiveGate().GetTLSSecretName(), dk.Namespace, "ag-cert", "ag-key")
		agTLSSecret.Data[dynakube.TLSServerCrtDataName] = []byte("ag-server-cert")
		err = mockK8sClient.Create(t.Context(), agTLSSecret)
		require.NoError(t, err)

		err = reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)
		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		assert.NotEqual(t, originalHash, statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash])
	})
	t.Run("annotation is updated when custom config ConfigMap gets updated", func(t *testing.T) {
		statefulSet := &appsv1.StatefulSet{}
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.CustomConfig = testCustomConfigConfigMapName

		customConfig := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: testCustomConfigConfigMapName, Namespace: dk.Namespace},
			Data:       map[string]string{runtimeConfigurationFilename: "original"},
		}

		mockK8sClient := fake.NewClient(dk, customConfig)
		mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

		reconciler := NewReconciler(mockK8sClient, mockK8sClient)
		err := reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)

		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		originalHash := statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash]
		require.NotEmpty(t, originalHash)

		customConfig.Data[runtimeConfigurationFilename] = "updated"

		err = mockK8sClient.Update(t.Context(), customConfig)
		require.NoError(t, err)

		err = reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)
		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		assert.NotEqual(t, originalHash, statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash])
	})
	t.Run("annotation is updated when custom certificates Secret gets updated", func(t *testing.T) {
		statefulSet := &appsv1.StatefulSet{}
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.CustomExtensionCertificates = "custom-certs"

		customCerts := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "custom-certs", Namespace: dk.Namespace},
			Data:       map[string][]byte{"ca.pem": []byte("original")},
		}

		mockK8sClient := fake.NewClient(dk, customCerts)
		mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

		reconciler := NewReconciler(mockK8sClient, mockK8sClient)
		err := reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)

		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		originalHash := statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash]
		require.NotEmpty(t, originalHash)

		customCerts.Data["ca.pem"] = []byte("updated")

		err = mockK8sClient.Update(t.Context(), customCerts)
		require.NoError(t, err)

		err = reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)
		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		assert.NotEqual(t, originalHash, statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash])
	})
	t.Run("missing custom config ConfigMap is tolerated and annotation is updated once it is created", func(t *testing.T) {
		statefulSet := &appsv1.StatefulSet{}
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.CustomConfig = testCustomConfigConfigMapName

		mockK8sClient := fake.NewClient(dk)
		mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

		reconciler := NewReconciler(mockK8sClient, mockK8sClient)
		err := reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)

		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		originalHash := statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash]
		require.NotEmpty(t, originalHash)

		customConfig := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: testCustomConfigConfigMapName, Namespace: dk.Namespace},
			Data:       map[string]string{runtimeConfigurationFilename: "original"},
		}

		err = mockK8sClient.Create(t.Context(), customConfig)
		require.NoError(t, err)

		err = reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)
		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		assert.NotEqual(t, originalHash, statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash])
	})
	t.Run("missing custom certificates Secret is tolerated and annotation is updated once it is created", func(t *testing.T) {
		statefulSet := &appsv1.StatefulSet{}
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.CustomExtensionCertificates = "custom-certs"

		mockK8sClient := fake.NewClient(dk)
		mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

		reconciler := NewReconciler(mockK8sClient, mockK8sClient)
		err := reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)

		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		originalHash := statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash]
		require.NotEmpty(t, originalHash)

		customCerts := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "custom-certs", Namespace: dk.Namespace},
			Data:       map[string][]byte{"ca.pem": []byte("original")},
		}

		err = mockK8sClient.Create(t.Context(), customCerts)
		require.NoError(t, err)

		err = reconciler.Reconcile(t.Context(), nil, dk)
		require.NoError(t, err)
		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		assert.NotEqual(t, originalHash, statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash])
	})
}

func TestTopologySpreadConstraints(t *testing.T) {
	t.Run("the default TopologySpreadConstraints", func(t *testing.T) {
		dk := getTestDynakube()
		statefulSet := getStatefulset(t, dk)
		appLabels := buildAppLabels(dk)
		assert.Equal(t, k8stopology.MaxOnePerNode(appLabels), statefulSet.Spec.Template.Spec.TopologySpreadConstraints)
	})

	t.Run("custom TopologySpreadConstraints", func(t *testing.T) {
		dk := getTestDynakube()

		customTopologySpreadConstraints := []corev1.TopologySpreadConstraint{
			{
				MaxSkew:           2,
				TopologyKey:       "kubernetes.io/hostname",
				WhenUnsatisfiable: "DoNotSchedule",
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{
						"a": "b",
					},
				},
			},
		}

		dk.Spec.Templates.ExtensionExecutionController.TopologySpreadConstraints = customTopologySpreadConstraints

		statefulSet := getStatefulset(t, dk)

		assert.Equal(t, customTopologySpreadConstraints, statefulSet.Spec.Template.Spec.TopologySpreadConstraints)
	})
}

func TestEnvironmentVariables(t *testing.T) {
	t.Run("default environment variables", func(t *testing.T) {
		dk := getTestDynakube()

		statefulSet := getStatefulset(t, dk)

		assert.Equal(t, corev1.EnvVar{Name: envTenantID, Value: dk.Status.ActiveGate.ConnectionInfo.TenantUUID}, statefulSet.Spec.Template.Spec.Containers[0].Env[0])
		assert.Equal(t, corev1.EnvVar{Name: envServerURL, Value: buildActiveGateServiceName(dk) + "." + dk.Namespace + ":443"}, statefulSet.Spec.Template.Spec.Containers[0].Env[1])
		assert.Equal(t, corev1.EnvVar{Name: envEECTokenPath, Value: eecTokenMountPath + "/" + eecConsts.TokenSecretKey}, statefulSet.Spec.Template.Spec.Containers[0].Env[2])
		assert.Equal(t, corev1.EnvVar{Name: envEECIngestPort, Value: strconv.Itoa(consts.ExtensionsDatasourceTargetPort)}, statefulSet.Spec.Template.Spec.Containers[0].Env[3])
		assert.Equal(t, corev1.EnvVar{Name: envExtensionsModuleExecPathName, Value: envExtensionsModuleExecPath}, statefulSet.Spec.Template.Spec.Containers[0].Env[4])
		assert.Equal(t, corev1.EnvVar{Name: envDsInstallDirName, Value: envDsInstallDir}, statefulSet.Spec.Template.Spec.Containers[0].Env[5])
		assert.Equal(t, corev1.EnvVar{Name: envK8sClusterID, Value: dk.Status.KubeSystemUUID}, statefulSet.Spec.Template.Spec.Containers[0].Env[6])
		assert.Equal(t, corev1.EnvVar{Name: envK8sClusterName, Value: dk.Status.KubernetesClusterName}, statefulSet.Spec.Template.Spec.Containers[0].Env[7])
		assert.Equal(t, corev1.EnvVar{Name: envK8sExtServiceURL, Value: "https://" + dk.Name + eecConsts.ExtensionControllerSuffix + "." + dk.Namespace}, statefulSet.Spec.Template.Spec.Containers[0].Env[8])
		assert.Equal(t, corev1.EnvVar{Name: envDSTokenPath, Value: eecTokenMountPath + "/" + consts.DatasourceTokenSecretKey}, statefulSet.Spec.Template.Spec.Containers[0].Env[9])
		assert.Equal(t, corev1.EnvVar{Name: envHTTPSCertPathPem, Value: envEECHTTPSCertPathPem}, statefulSet.Spec.Template.Spec.Containers[0].Env[10])
		assert.Equal(t, corev1.EnvVar{Name: envHTTPSPrivKeyPathPem, Value: envEECHTTPSPrivKeyPathPem}, statefulSet.Spec.Template.Spec.Containers[0].Env[11])
		assert.NotContains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envRuntimeConfigMountPath, Value: runtimeMountPath + customConfigMountPath + "/" + runtimeConfigurationFilename})
		assert.NotContains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envCustomCertificateMountPath, Value: runtimeMountPath + customCertificateMountPath})
		assert.NotContains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envRuntimeConfigMountPath, Value: customConfigMountPath + "/" + runtimeConfigurationFilename})
		assert.NotContains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envCustomCertificateMountPath, Value: customCertificateMountPath})

		enableLegacyVolumeMounts(dk)
		statefulSet = getStatefulset(t, dk)

		assert.Equal(t, corev1.EnvVar{Name: envTenantID, Value: dk.Status.ActiveGate.ConnectionInfo.TenantUUID}, statefulSet.Spec.Template.Spec.Containers[0].Env[0])
		assert.Equal(t, corev1.EnvVar{Name: envServerURL, Value: buildActiveGateServiceName(dk) + "." + dk.Namespace + ":443"}, statefulSet.Spec.Template.Spec.Containers[0].Env[1])
		assert.Equal(t, corev1.EnvVar{Name: envEECTokenPath, Value: runtimeMountPath + eecTokenMountPath + "/" + eecConsts.TokenSecretKey}, statefulSet.Spec.Template.Spec.Containers[0].Env[2])
		assert.Equal(t, corev1.EnvVar{Name: envEECIngestPort, Value: strconv.Itoa(consts.ExtensionsDatasourceTargetPort)}, statefulSet.Spec.Template.Spec.Containers[0].Env[3])
		assert.Equal(t, corev1.EnvVar{Name: envExtensionsModuleExecPathName, Value: envExtensionsModuleExecPath}, statefulSet.Spec.Template.Spec.Containers[0].Env[4])
		assert.Equal(t, corev1.EnvVar{Name: envDsInstallDirName, Value: envDsInstallDir}, statefulSet.Spec.Template.Spec.Containers[0].Env[5])
		assert.Equal(t, corev1.EnvVar{Name: envK8sClusterID, Value: dk.Status.KubeSystemUUID}, statefulSet.Spec.Template.Spec.Containers[0].Env[6])
		assert.Equal(t, corev1.EnvVar{Name: envK8sClusterName, Value: dk.Status.KubernetesClusterName}, statefulSet.Spec.Template.Spec.Containers[0].Env[7])
		assert.Equal(t, corev1.EnvVar{Name: envK8sExtServiceURL, Value: "https://" + dk.Name + eecConsts.ExtensionControllerSuffix + "." + dk.Namespace}, statefulSet.Spec.Template.Spec.Containers[0].Env[8])
		assert.Equal(t, corev1.EnvVar{Name: envDSTokenPath, Value: runtimeMountPath + eecTokenMountPath + "/" + consts.DatasourceTokenSecretKey}, statefulSet.Spec.Template.Spec.Containers[0].Env[9])
		assert.Equal(t, corev1.EnvVar{Name: envHTTPSCertPathPem, Value: runtimeMountPath + envEECHTTPSCertPathPem}, statefulSet.Spec.Template.Spec.Containers[0].Env[10])
		assert.Equal(t, corev1.EnvVar{Name: envHTTPSPrivKeyPathPem, Value: runtimeMountPath + envEECHTTPSPrivKeyPathPem}, statefulSet.Spec.Template.Spec.Containers[0].Env[11])
		assert.NotContains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envRuntimeConfigMountPath, Value: runtimeMountPath + customConfigMountPath + "/" + runtimeConfigurationFilename})
		assert.NotContains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envCustomCertificateMountPath, Value: runtimeMountPath + customCertificateMountPath})
		assert.NotContains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envRuntimeConfigMountPath, Value: customConfigMountPath + "/" + runtimeConfigurationFilename})
		assert.NotContains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envCustomCertificateMountPath, Value: customCertificateMountPath})
	})

	t.Run("environment variables with custom EEC tls certificate", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.TLSRefName = "custom-tls"

		statefulSet := getStatefulset(t, dk)
		assert.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envHTTPSCertPathPem, Value: envEECHTTPSCertPathPem})
		assert.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envHTTPSPrivKeyPathPem, Value: envEECHTTPSPrivKeyPathPem})

		enableLegacyVolumeMounts(dk)
		statefulSet = getStatefulset(t, dk)
		assert.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envHTTPSCertPathPem, Value: runtimeMountPath + envEECHTTPSCertPathPem})
		assert.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envHTTPSPrivKeyPathPem, Value: runtimeMountPath + envEECHTTPSPrivKeyPathPem})
	})

	t.Run("environment variables with custom EEC config", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.CustomConfig = "abc"

		statefulSet := getStatefulset(t, dk)
		assert.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envRuntimeConfigMountPath, Value: customConfigMountPath + "/" + runtimeConfigurationFilename})

		enableLegacyVolumeMounts(dk)
		statefulSet = getStatefulset(t, dk)
		assert.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envRuntimeConfigMountPath, Value: runtimeMountPath + customConfigMountPath + "/" + runtimeConfigurationFilename})
	})

	t.Run("environment variables with certificate for extension signature verification", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.CustomExtensionCertificates = "test"

		statefulSet := getStatefulset(t, dk)
		assert.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envCustomCertificateMountPath, Value: customCertificateMountPath})

		enableLegacyVolumeMounts(dk)
		statefulSet = getStatefulset(t, dk)
		assert.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, corev1.EnvVar{Name: envCustomCertificateMountPath, Value: runtimeMountPath + customCertificateMountPath})
	})
}

func TestLegacyVolumeMounts(t *testing.T) {
	t.Cleanup(version.DisableCacheForTest(123))

	t.Run("volume mounts, AG cert disabled", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		disableAutomaticAGCertificate(dk)
		statefulSet := getStatefulset(t, dk)
		expectedVolumeMounts := []corev1.VolumeMount{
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
			{
				Name:      activeGateTrustedCertVolumeName,
				MountPath: runtimeMountPath + activeGateTrustedCertMountPath,
				ReadOnly:  true,
			},
		}
		assert.Equal(t, expectedVolumeMounts, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts)
	})
	t.Run("volume mounts", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		statefulSet := getStatefulset(t, dk)
		expectedVolumeMounts := []corev1.VolumeMount{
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
			{
				Name:      activeGateTrustedCertVolumeName,
				MountPath: runtimeMountPath + activeGateTrustedCertMountPath,
				ReadOnly:  true,
			},
		}
		assert.Equal(t, expectedVolumeMounts, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts)
	})
	t.Run("volume mounts with PVC, AG cert disabled", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		disableAutomaticAGCertificate(dk)
		dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim = &corev1.PersistentVolumeClaimSpec{
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: resource.MustParse("1Gi"),
				},
			},
		}
		statefulSet := getStatefulset(t, dk)
		expectedVolumeMounts := []corev1.VolumeMount{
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
			{
				Name:      activeGateTrustedCertVolumeName,
				MountPath: runtimeMountPath + activeGateTrustedCertMountPath,
				ReadOnly:  true,
			},
		}
		assert.Equal(t, expectedVolumeMounts, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts)
	})
	t.Run("volume mounts when set custom EEC tls certificate", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		dk.Spec.Templates.ExtensionExecutionController.TLSRefName = "custom-tls"
		statefulSet := getStatefulset(t, dk)
		expectedVolumeMount := corev1.VolumeMount{
			Name:      httpsCertVolumeName,
			MountPath: runtimeMountPath + httpsCertMountPath,
			ReadOnly:  true,
		}
		assert.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts, expectedVolumeMount)
	})
	t.Run("volume mounts when set certificate for extension signature verification", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		dk.Spec.Templates.ExtensionExecutionController.CustomExtensionCertificates = "custom-certs"
		statefulSet := getStatefulset(t, dk)
		expectedVolumeMount := corev1.VolumeMount{
			Name:      customCertificateVolumeName,
			MountPath: runtimeMountPath + customCertificateMountPath,
			ReadOnly:  true,
		}
		assert.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts, expectedVolumeMount)
	})
	t.Run("volume mounts with custom configuration, AG cert disabled", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		disableAutomaticAGCertificate(dk)
		dk.Spec.Templates.ExtensionExecutionController.CustomConfig = testCustomConfigConfigMapName
		statefulSet := getStatefulset(t, dk)
		expectedVolumeMounts := []corev1.VolumeMount{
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
			{
				Name:      customConfigVolumeName,
				MountPath: runtimeMountPath + customConfigMountPath,
				ReadOnly:  true,
			},
			{
				Name:      activeGateTrustedCertVolumeName,
				MountPath: runtimeMountPath + activeGateTrustedCertMountPath,
				ReadOnly:  true,
			},
		}
		assert.Equal(t, expectedVolumeMounts, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts)
	})
	t.Run("volume mounts with custom configuration", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		dk.Spec.Templates.ExtensionExecutionController.CustomConfig = testCustomConfigConfigMapName
		statefulSet := getStatefulset(t, dk)
		expectedVolumeMounts := []corev1.VolumeMount{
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
			{
				Name:      customConfigVolumeName,
				MountPath: runtimeMountPath + customConfigMountPath,
				ReadOnly:  true,
			},
			{
				Name:      activeGateTrustedCertVolumeName,
				MountPath: runtimeMountPath + activeGateTrustedCertMountPath,
				ReadOnly:  true,
			},
		}
		assert.Equal(t, expectedVolumeMounts, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts)
	})
}

func TestVolumeMounts(t *testing.T) {
	t.Run("volume mounts, AG cert disabled", func(t *testing.T) {
		dk := getTestDynakube()
		disableAutomaticAGCertificate(dk)
		statefulSet := getStatefulset(t, dk)

		expectedVolumeMounts := []corev1.VolumeMount{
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
			{
				Name:      activeGateTrustedCertVolumeName,
				MountPath: activeGateTrustedCertMountPath,
				ReadOnly:  true,
			},
		}
		assert.Equal(t, expectedVolumeMounts, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts)
	})

	t.Run("volume mounts", func(t *testing.T) {
		dk := getTestDynakube()
		statefulSet := getStatefulset(t, dk)

		expectedVolumeMounts := []corev1.VolumeMount{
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
			{
				Name:      activeGateTrustedCertVolumeName,
				MountPath: activeGateTrustedCertMountPath,
				ReadOnly:  true,
			},
		}
		assert.Equal(t, expectedVolumeMounts, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts)
	})

	t.Run("volume mounts with PVC, AG cert disabled", func(t *testing.T) {
		dk := getTestDynakube()
		disableAutomaticAGCertificate(dk)
		dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim = &corev1.PersistentVolumeClaimSpec{
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: resource.MustParse("1Gi"),
				},
			},
		}

		statefulSet := getStatefulset(t, dk)

		expectedVolumeMounts := []corev1.VolumeMount{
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
			{
				Name:      activeGateTrustedCertVolumeName,
				MountPath: activeGateTrustedCertMountPath,
				ReadOnly:  true,
			},
		}
		assert.Equal(t, expectedVolumeMounts, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts)
	})

	t.Run("volume mounts when set custom EEC tls certificate", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.TLSRefName = "custom-tls"
		statefulSet := getStatefulset(t, dk)

		expectedVolumeMount := corev1.VolumeMount{
			Name:      httpsCertVolumeName,
			MountPath: httpsCertMountPath,
			ReadOnly:  true,
		}
		assert.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts, expectedVolumeMount)
	})

	t.Run("volume mounts when set certificate for extension signature verification", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.CustomExtensionCertificates = "custom-certs"
		statefulSet := getStatefulset(t, dk)

		expectedVolumeMount := corev1.VolumeMount{
			Name:      customCertificateVolumeName,
			MountPath: customCertificateMountPath,
			ReadOnly:  true,
		}
		assert.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts, expectedVolumeMount)
	})

	t.Run("volume mounts with custom configuration, AG cert disabled", func(t *testing.T) {
		dk := getTestDynakube()
		disableAutomaticAGCertificate(dk)
		dk.Spec.Templates.ExtensionExecutionController.CustomConfig = testCustomConfigConfigMapName

		statefulSet := getStatefulset(t, dk)

		expectedVolumeMounts := []corev1.VolumeMount{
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
			{
				Name:      customConfigVolumeName,
				MountPath: customConfigMountPath,
				ReadOnly:  true,
			},
			{
				Name:      activeGateTrustedCertVolumeName,
				MountPath: activeGateTrustedCertMountPath,
				ReadOnly:  true,
			},
		}
		assert.Equal(t, expectedVolumeMounts, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts)
	})

	t.Run("volume mounts with custom configuration", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.CustomConfig = testCustomConfigConfigMapName

		statefulSet := getStatefulset(t, dk)

		expectedVolumeMounts := []corev1.VolumeMount{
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
			{
				Name:      customConfigVolumeName,
				MountPath: customConfigMountPath,
				ReadOnly:  true,
			},
			{
				Name:      activeGateTrustedCertVolumeName,
				MountPath: activeGateTrustedCertMountPath,
				ReadOnly:  true,
			},
		}
		assert.Equal(t, expectedVolumeMounts, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts)
	})
}

func TestAffinity(t *testing.T) {
	t.Run("affinity", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim = &corev1.PersistentVolumeClaimSpec{
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: resource.MustParse("1Gi"),
				},
			},
		}

		statefulSet := getStatefulset(t, dk)

		expectedAffinity := k8saffinity.NewMultiArchNodeAffinity()
		assert.Equal(t, expectedAffinity, *statefulSet.Spec.Template.Spec.Affinity)
	})
}

func TestImagePullSecrets(t *testing.T) {
	t.Setenv(k8senv.DTOperatorPullSecretEnvName, "")

	t.Run("no pull secrets when only tenant registry pull secret exists", func(t *testing.T) {
		statefulSet := getStatefulset(t, getTestDynakube())

		// EEC does not pull from the tenant registry, so the operator-generated pull secret must not be mounted
		assert.Empty(t, statefulSet.Spec.Template.Spec.ImagePullSecrets)
	})

	t.Run("custom pull secret, no tenant registry pull secret", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.CustomPullSecret = testEECPullSecret

		statefulSet := getStatefulset(t, dk)

		require.Len(t, statefulSet.Spec.Template.Spec.ImagePullSecrets, 1)

		assert.Contains(t, statefulSet.Spec.Template.Spec.ImagePullSecrets, corev1.LocalObjectReference{Name: dk.Spec.CustomPullSecret})
		assert.NotContains(t, statefulSet.Spec.Template.Spec.ImagePullSecrets, dk.TenantRegistryPullSecretReferences())
	})
}

func TestResources(t *testing.T) {
	t.Run("no resources", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.CustomPullSecret = testEECPullSecret

		statefulSet := getStatefulset(t, dk)

		assert.Empty(t, statefulSet.Spec.Template.Spec.Containers[0].Resources)
	})

	t.Run("custom resources", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.Resources = corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceMemory: resource.MustParse("1Gi"),
			},
		}

		statefulSet := getStatefulset(t, dk)

		assert.Equal(t, dk.Spec.Templates.ExtensionExecutionController.Resources, statefulSet.Spec.Template.Spec.Containers[0].Resources)
	})
}

func TestLabels(t *testing.T) {
	t.Run("the default labels", func(t *testing.T) {
		dk := getTestDynakube()

		statefulSet := getStatefulset(t, dk)

		appLabels := buildAppLabels(dk)

		assert.Equal(t, appLabels.BuildLabels(), statefulSet.Labels)
		assert.Equal(t, &metav1.LabelSelector{MatchLabels: appLabels.BuildMatchLabels()}, statefulSet.Spec.Selector)
		assert.Equal(t, appLabels.BuildLabels(), statefulSet.Spec.Template.Labels)
	})

	t.Run("custom labels", func(t *testing.T) {
		dk := getTestDynakube()
		customLabels := map[string]string{
			"a": "b",
		}
		dk.Spec.Templates.ExtensionExecutionController.Labels = customLabels

		statefulSet := getStatefulset(t, dk)

		appLabels := buildAppLabels(dk)
		podLabels := maputils.MergeMap(customLabels, appLabels.BuildLabels())

		assert.Equal(t, appLabels.BuildLabels(), statefulSet.Labels)
		assert.Equal(t, &metav1.LabelSelector{MatchLabels: appLabels.BuildMatchLabels()}, statefulSet.Spec.Selector)
		assert.Equal(t, podLabels, statefulSet.Spec.Template.Labels)
	})
}

func TestAnnotations(t *testing.T) {
	t.Run("the default annotations", func(t *testing.T) {
		statefulSet := getStatefulset(t, getTestDynakube())

		assert.Len(t, statefulSet.Annotations, 2)
		require.Len(t, statefulSet.Spec.Template.Annotations, 1)
		assert.NotEmpty(t, statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash])
	})

	t.Run("custom annotations", func(t *testing.T) {
		dk := getTestDynakube()
		customAnnotations := map[string]string{
			"a": "b",
		}
		dk.Spec.Templates.ExtensionExecutionController.Annotations = customAnnotations

		statefulSet := getStatefulset(t, dk)

		assert.Len(t, statefulSet.Annotations, 2)
		assert.Empty(t, statefulSet.Annotations["a"])
		require.Len(t, statefulSet.Spec.Template.Annotations, 2)
		assert.Equal(t, "b", statefulSet.Spec.Template.Annotations["a"])
		assert.NotEmpty(t, statefulSet.Spec.Template.Annotations[api.AnnotationExtensionsConfigurationHash])
	})
}

func TestTolerations(t *testing.T) {
	t.Run("the default tolerations", func(t *testing.T) {
		statefulSet := getStatefulset(t, getTestDynakube())

		assert.Empty(t, statefulSet.Spec.Template.Spec.Tolerations)
	})

	t.Run("custom tolerations", func(t *testing.T) {
		dk := getTestDynakube()

		customTolerations := []corev1.Toleration{
			{
				Key:      "a",
				Operator: corev1.TolerationOpEqual,
				Value:    "b",
				Effect:   corev1.TaintEffectNoSchedule,
			},
		}
		dk.Spec.Templates.ExtensionExecutionController.Tolerations = customTolerations

		statefulSet := getStatefulset(t, dk)

		assert.Equal(t, customTolerations, statefulSet.Spec.Template.Spec.Tolerations)
	})
}

func TestPersistentVolumeClaim(t *testing.T) {
	t.Run("default PVC", func(t *testing.T) {
		dk := getTestDynakube()
		statefulSet := getStatefulset(t, dk)

		require.Len(t, statefulSet.Spec.VolumeClaimTemplates, 1)

		require.Len(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.AccessModes, 1)
		assert.Equal(t, corev1.ReadWriteOnce, statefulSet.Spec.VolumeClaimTemplates[0].Spec.AccessModes[0])

		assert.Empty(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.Resources.Limits)
		require.Len(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests, 1)
		assert.Equal(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests[corev1.ResourceStorage], resource.MustParse("2Gi"))

		assert.Nil(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.Selector)
		assert.Nil(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.StorageClassName)
		assert.Empty(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.VolumeName)
		assert.Nil(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.VolumeMode)
		assert.Nil(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.DataSource)
		assert.Nil(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.DataSourceRef)

		require.NotNil(t, statefulSet.Spec.PersistentVolumeClaimRetentionPolicy)
		assert.Equal(t, appsv1.DeletePersistentVolumeClaimRetentionPolicyType, statefulSet.Spec.PersistentVolumeClaimRetentionPolicy.WhenDeleted)
		assert.Equal(t, appsv1.DeletePersistentVolumeClaimRetentionPolicyType, statefulSet.Spec.PersistentVolumeClaimRetentionPolicy.WhenScaled)
	})

	t.Run("legacy mounts default PVC size", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		statefulSet := getStatefulset(t, dk)

		assert.Equal(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests[corev1.ResourceStorage], resource.MustParse("1Gi"))
	})

	t.Run("no PVC spec, UseEphemeralVolume set to true", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume = new(true)
		statefulSet := getStatefulset(t, dk)

		assert.Empty(t, statefulSet.Spec.VolumeClaimTemplates)
		assert.Nil(t, statefulSet.Spec.PersistentVolumeClaimRetentionPolicy)
	})

	t.Run("empty PVC spec, UseEphemeralVolume set to false", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume = new(false)
		dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim = &corev1.PersistentVolumeClaimSpec{}
		statefulSet := getStatefulset(t, dk)

		assert.Len(t, statefulSet.Spec.VolumeClaimTemplates, 1)
	})
	t.Run("empty PVC spec, UseEphemeralVolume set to true", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume = new(true)
		dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim = &corev1.PersistentVolumeClaimSpec{}
		statefulSet := getStatefulset(t, dk)

		assert.Empty(t, statefulSet.Spec.VolumeClaimTemplates)
		assert.Nil(t, statefulSet.Spec.PersistentVolumeClaimRetentionPolicy)
	})

	t.Run("PVC spec, UseEphemeralVolume set to false", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume = new(false)
		dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim = &corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{
				corev1.ReadWriteOncePod,
			},
		}
		statefulSet := getStatefulset(t, dk)

		require.Len(t, statefulSet.Spec.VolumeClaimTemplates, 1)
		require.Len(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.AccessModes, 1)
		assert.Equal(t, corev1.ReadWriteOncePod, statefulSet.Spec.VolumeClaimTemplates[0].Spec.AccessModes[0])
	})
	t.Run("PVC spec, UseEphemeralVolume set to true", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume = new(true)
		dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim = &corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{
				corev1.ReadWriteOncePod,
			},
		}
		statefulSet := getStatefulset(t, dk)

		assert.Empty(t, statefulSet.Spec.VolumeClaimTemplates)
		assert.Nil(t, statefulSet.Spec.PersistentVolumeClaimRetentionPolicy)
	})

	t.Run("PVC spec transferred to statefulset", func(t *testing.T) {
		storageClassName := "standard"

		dk := getTestDynakube()

		dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim = &corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOncePod},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: resource.MustParse("2Gi"),
				},
				Limits: corev1.ResourceList{
					corev1.ResourceStorage: resource.MustParse("4Gi"),
				},
			},
			StorageClassName: &storageClassName,
		}

		statefulSet := getStatefulset(t, dk)

		require.Len(t, statefulSet.Spec.VolumeClaimTemplates, 1)
		require.Len(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.AccessModes, 1)
		assert.Equal(t, dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim.AccessModes[0], statefulSet.Spec.VolumeClaimTemplates[0].Spec.AccessModes[0])
		assert.Nil(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.Selector)
		assert.Equal(t, dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim.Resources.Limits, statefulSet.Spec.VolumeClaimTemplates[0].Spec.Resources.Limits)
		assert.Equal(t, dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim.Resources.Requests, statefulSet.Spec.VolumeClaimTemplates[0].Spec.Resources.Requests)
		assert.Empty(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.VolumeName)
		assert.Equal(t, *dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim.StorageClassName, *statefulSet.Spec.VolumeClaimTemplates[0].Spec.StorageClassName)
		assert.Nil(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.VolumeMode)
		assert.Nil(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.DataSource)
		assert.Nil(t, statefulSet.Spec.VolumeClaimTemplates[0].Spec.DataSourceRef)

		require.NotNil(t, statefulSet.Spec.PersistentVolumeClaimRetentionPolicy)
		assert.Equal(t, appsv1.DeletePersistentVolumeClaimRetentionPolicyType, statefulSet.Spec.PersistentVolumeClaimRetentionPolicy.WhenDeleted)
		assert.Equal(t, appsv1.DeletePersistentVolumeClaimRetentionPolicyType, statefulSet.Spec.PersistentVolumeClaimRetentionPolicy.WhenScaled)
	})
}

func TestServiceAccountName(t *testing.T) {
	t.Run("serviceAccountName is set", func(t *testing.T) {
		statefulSet := getStatefulset(t, getTestDynakube())

		assert.Equal(t, serviceAccountName, statefulSet.Spec.Template.Spec.ServiceAccountName)
		assert.Equal(t, serviceAccountName, statefulSet.Spec.Template.Spec.DeprecatedServiceAccount)
	})
}

func TestSecurityContext(t *testing.T) {
	t.Cleanup(version.DisableCacheForTest(123))

	t.Run("securityContext is set", func(t *testing.T) {
		statefulSet := getStatefulset(t, getTestDynakube())

		require.NotNil(t, statefulSet.Spec.Template.Spec.SecurityContext)
		assert.Equal(t, corev1.SeccompProfileTypeRuntimeDefault, statefulSet.Spec.Template.Spec.SecurityContext.SeccompProfile.Type)

		require.NotNil(t, statefulSet.Spec.Template.Spec.Containers[0].SecurityContext)
		assert.Equal(t, int64(1001), *statefulSet.Spec.Template.Spec.Containers[0].SecurityContext.RunAsUser)
		assert.Equal(t, int64(1001), *statefulSet.Spec.Template.Spec.Containers[0].SecurityContext.RunAsGroup)
		assert.False(t, *statefulSet.Spec.Template.Spec.Containers[0].SecurityContext.Privileged)
		assert.True(t, *statefulSet.Spec.Template.Spec.Containers[0].SecurityContext.RunAsNonRoot)
		assert.True(t, *statefulSet.Spec.Template.Spec.Containers[0].SecurityContext.ReadOnlyRootFilesystem)
		assert.False(t, *statefulSet.Spec.Template.Spec.Containers[0].SecurityContext.AllowPrivilegeEscalation)

		require.Len(t, statefulSet.Spec.Template.Spec.Containers[0].SecurityContext.Capabilities.Drop, 1)
		assert.Equal(t, corev1.Capability("ALL"), statefulSet.Spec.Template.Spec.Containers[0].SecurityContext.Capabilities.Drop[0])
	})
}

func TestUpdateStrategy(t *testing.T) {
	t.Run("the default update strategy is set", func(t *testing.T) {
		statefulSet := getStatefulset(t, getTestDynakube())

		assert.NotNil(t, statefulSet.Spec.UpdateStrategy.RollingUpdate.Partition)
		assert.NotEmpty(t, statefulSet.Spec.UpdateStrategy.Type)
	})
}

func TestLegacyVolumes(t *testing.T) {
	t.Run("volumes without PVC, AG cert disabled", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		disableAutomaticAGCertificate(dk)
		dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume = new(true)

		statefulSet := getStatefulset(t, dk)

		mode := int32(0o640)
		expectedVolumes := []corev1.Volume{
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
			{
				Name:     runtimeVolumeName,
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
			{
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
			},
		}

		assert.Equal(t, expectedVolumes, statefulSet.Spec.Template.Spec.Volumes)
	})

	t.Run("volumes without PVC", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume = new(true)

		statefulSet := getStatefulset(t, dk)

		mode := int32(0o640)
		expectedVolumes := []corev1.Volume{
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
			{
				Name:     runtimeVolumeName,
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
			{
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
			},
		}

		assert.Equal(t, expectedVolumes, statefulSet.Spec.Template.Spec.Volumes)
	})

	t.Run("volumes with PVC, AG cert disabled", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		disableAutomaticAGCertificate(dk)
		dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim = &corev1.PersistentVolumeClaimSpec{
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: resource.MustParse("1Gi"),
				},
			},
		}

		statefulSet := getStatefulset(t, dk)

		mode := int32(0o640)
		expectedVolumes := []corev1.Volume{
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
			{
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
			},
		}

		assert.Equal(t, expectedVolumes, statefulSet.Spec.Template.Spec.Volumes)
	})

	t.Run("volumes with PVC", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim = &corev1.PersistentVolumeClaimSpec{
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: resource.MustParse("1Gi"),
				},
			},
		}

		statefulSet := getStatefulset(t, dk)

		mode := int32(0o640)
		expectedVolumes := []corev1.Volume{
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
			{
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
			},
		}

		assert.Equal(t, expectedVolumes, statefulSet.Spec.Template.Spec.Volumes)
	})

	t.Run("volumes without PVC and with custom configuration, AG cert disabled", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		disableAutomaticAGCertificate(dk)
		dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume = new(true)
		dk.Spec.Templates.ExtensionExecutionController.CustomConfig = testCustomConfigConfigMapName

		statefulSet := getStatefulset(t, dk)

		mode := int32(0o640)
		expectedVolumes := []corev1.Volume{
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
			{
				Name:     runtimeVolumeName,
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
			{
				Name: customConfigVolumeName,
				ConfigMap: &corev1.ConfigMapVolumeSource{
					Name: testCustomConfigConfigMapName,
				},
			},
			{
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
			},
		}

		assert.Equal(t, expectedVolumes, statefulSet.Spec.Template.Spec.Volumes)
	})

	t.Run("volumes without PVC and with custom configuration", func(t *testing.T) {
		dk := getTestDynakube()
		enableLegacyVolumeMounts(dk)
		dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume = new(true)
		dk.Spec.Templates.ExtensionExecutionController.CustomConfig = testCustomConfigConfigMapName

		statefulSet := getStatefulset(t, dk)

		mode := int32(0o640)
		expectedVolumes := []corev1.Volume{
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
			{
				Name:     runtimeVolumeName,
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
			{
				Name: customConfigVolumeName,
				ConfigMap: &corev1.ConfigMapVolumeSource{
					Name: testCustomConfigConfigMapName,
				},
			},
			{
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
			},
		}

		assert.Equal(t, expectedVolumes, statefulSet.Spec.Template.Spec.Volumes)
	})
}

func TestVolumes(t *testing.T) {
	t.Run("volumes without PVC, AG cert disabled", func(t *testing.T) {
		dk := getTestDynakube()
		disableAutomaticAGCertificate(dk)
		dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume = new(true)

		statefulSet := getStatefulset(t, dk)

		mode := int32(0o640)
		expectedVolumes := []corev1.Volume{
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
			{
				Name:     runtimeVolumeName,
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
			{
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
			},
		}

		assert.Equal(t, expectedVolumes, statefulSet.Spec.Template.Spec.Volumes)
	})

	t.Run("volumes without PVC", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume = new(true)

		statefulSet := getStatefulset(t, dk)

		mode := int32(0o640)
		expectedVolumes := []corev1.Volume{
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
			{
				Name:     runtimeVolumeName,
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
			{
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
			},
		}

		assert.Equal(t, expectedVolumes, statefulSet.Spec.Template.Spec.Volumes)
	})

	t.Run("volumes with PVC, AG cert disabled", func(t *testing.T) {
		dk := getTestDynakube()
		disableAutomaticAGCertificate(dk)
		dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim = &corev1.PersistentVolumeClaimSpec{
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: resource.MustParse("1Gi"),
				},
			},
		}

		statefulSet := getStatefulset(t, dk)

		mode := int32(0o640)
		expectedVolumes := []corev1.Volume{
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
			{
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
			},
		}

		assert.Equal(t, expectedVolumes, statefulSet.Spec.Template.Spec.Volumes)
	})

	t.Run("volumes with PVC", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.PersistentVolumeClaim = &corev1.PersistentVolumeClaimSpec{
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: resource.MustParse("1Gi"),
				},
			},
		}

		statefulSet := getStatefulset(t, dk)

		mode := int32(0o640)
		expectedVolumes := []corev1.Volume{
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
			{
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
			},
		}

		assert.Equal(t, expectedVolumes, statefulSet.Spec.Template.Spec.Volumes)
	})

	t.Run("volumes without PVC and with custom configuration, AG cert disabled", func(t *testing.T) {
		dk := getTestDynakube()
		disableAutomaticAGCertificate(dk)
		dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume = new(true)
		dk.Spec.Templates.ExtensionExecutionController.CustomConfig = testCustomConfigConfigMapName

		statefulSet := getStatefulset(t, dk)

		mode := int32(0o640)
		expectedVolumes := []corev1.Volume{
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
			{
				Name:     runtimeVolumeName,
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
			{
				Name: customConfigVolumeName,
				ConfigMap: &corev1.ConfigMapVolumeSource{
					Name: testCustomConfigConfigMapName,
				},
			},
			{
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
			},
		}

		assert.Equal(t, expectedVolumes, statefulSet.Spec.Template.Spec.Volumes)
	})

	t.Run("volumes without PVC and with custom configuration", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.UseEphemeralVolume = new(true)
		dk.Spec.Templates.ExtensionExecutionController.CustomConfig = testCustomConfigConfigMapName

		statefulSet := getStatefulset(t, dk)

		mode := int32(0o640)
		expectedVolumes := []corev1.Volume{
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
			{
				Name:     runtimeVolumeName,
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
			{
				Name: customConfigVolumeName,
				ConfigMap: &corev1.ConfigMapVolumeSource{
					Name: testCustomConfigConfigMapName,
				},
			},
			{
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
			},
		}

		assert.Equal(t, expectedVolumes, statefulSet.Spec.Template.Spec.Volumes)
	})

	t.Run("Custom EEC tls certificate is mounted to EEC", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.TLSRefName = "custom-tls"

		expectedVolume := corev1.Volume{
			Name: httpsCertVolumeName,
			Secret: &corev1.SecretVolumeSource{
				SecretName:  "custom-tls",
				DefaultMode: new(int32(0o640)),
			},
		}

		statefulSet := getStatefulset(t, dk)
		require.Contains(t, statefulSet.Spec.Template.Spec.Volumes, expectedVolume)

		enableLegacyVolumeMounts(dk)
		statefulSet = getStatefulset(t, dk)

		require.Contains(t, statefulSet.Spec.Template.Spec.Volumes, expectedVolume)
	})

	t.Run("volumes with certificate for extension signature verification", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.CustomExtensionCertificates = "custom-certs"

		expectedVolume := corev1.Volume{
			Name: customCertificateVolumeName,
			Secret: &corev1.SecretVolumeSource{
				SecretName:  "custom-certs",
				DefaultMode: new(int32(0o640)),
			},
		}

		statefulSet := getStatefulset(t, dk)
		require.Contains(t, statefulSet.Spec.Template.Spec.Volumes, expectedVolume)

		enableLegacyVolumeMounts(dk)
		statefulSet = getStatefulset(t, dk)
		require.Contains(t, statefulSet.Spec.Template.Spec.Volumes, expectedVolume)
	})
}

func TestActiveGateVolumes(t *testing.T) {
	tlsSecretName := "ag-ca"
	expectedEnvVar := corev1.EnvVar{Name: envActiveGateTrustedCertName, Value: envActiveGateTrustedCert}
	expectedVolumeMount := corev1.VolumeMount{
		Name:      activeGateTrustedCertVolumeName,
		MountPath: activeGateTrustedCertMountPath,
		ReadOnly:  true,
	}
	defaultMode := int32(0o640)
	expectedVolume := corev1.Volume{
		Name: activeGateTrustedCertVolumeName,
		Secret: &corev1.SecretVolumeSource{
			DefaultMode: &defaultMode,
			SecretName:  tlsSecretName,
			Items: []corev1.KeyToPath{
				{
					Key:  dynakube.TLSServerCrtDataName,
					Path: dynakube.TLSServerCrtDataName,
				},
			},
		},
	}
	expectedAutoAgCertVolume := corev1.Volume{
		Name: activeGateTrustedCertVolumeName,
		Secret: &corev1.SecretVolumeSource{
			DefaultMode: &defaultMode,
			SecretName:  testDynakubeName + activegate.TLSSecretSuffix,
			Items: []corev1.KeyToPath{
				{
					Key:  dynakube.TLSServerCrtDataName,
					Path: dynakube.TLSServerCrtDataName,
				},
			},
		},
	}

	t.Run("volumes with custom ActiveGate tls certificate", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.ActiveGate.TLSSecretName = tlsSecretName
		statefulSet := getStatefulset(t, dk)

		require.NotEmpty(t, statefulSet.Spec.Template.Spec.Containers)
		require.NotEmpty(t, statefulSet.Spec.Template.Spec.Volumes)

		require.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, expectedEnvVar)
		require.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts, expectedVolumeMount)
		require.Contains(t, statefulSet.Spec.Template.Spec.Volumes, expectedVolume)
	})

	t.Run("volumes with automatically created ActiveGate tls certificate", func(t *testing.T) {
		dk := getTestDynakube()
		statefulSet := getStatefulset(t, dk)

		require.NotEmpty(t, statefulSet.Spec.Template.Spec.Containers)
		require.NotEmpty(t, statefulSet.Spec.Template.Spec.Volumes)

		require.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, expectedEnvVar)
		require.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts, expectedVolumeMount)
		require.Contains(t, statefulSet.Spec.Template.Spec.Volumes, expectedAutoAgCertVolume)
	})

	t.Run("volumes without custom ActiveGate tls certificate", func(t *testing.T) {
		dk := getTestDynakube()
		disableAutomaticAGCertificate(dk)
		statefulSet := getStatefulset(t, dk)

		require.NotEmpty(t, statefulSet.Spec.Template.Spec.Containers)
		require.NotEmpty(t, statefulSet.Spec.Template.Spec.Volumes)

		require.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, expectedEnvVar)
		require.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts, expectedVolumeMount)
		require.Contains(t, statefulSet.Spec.Template.Spec.Volumes, expectedAutoAgCertVolume)
	})

	t.Run("volumes with TrustedCAs certificates, AG cert disabled", func(t *testing.T) {
		dk := getTestDynakube()
		disableAutomaticAGCertificate(dk)
		dk.Spec.TrustedCAs = "custom-tls"
		statefulSet := getStatefulset(t, dk)

		require.NotEmpty(t, statefulSet.Spec.Template.Spec.Containers)
		require.NotEmpty(t, statefulSet.Spec.Template.Spec.Volumes)

		require.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, expectedEnvVar)
		require.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts, expectedVolumeMount)
		require.Contains(t, statefulSet.Spec.Template.Spec.Volumes, expectedAutoAgCertVolume)
	})

	t.Run("volumes with TrustedCAs certificates and automatically created ActiveGate tls certificate", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.TrustedCAs = "custom-tls"
		statefulSet := getStatefulset(t, dk)

		require.NotEmpty(t, statefulSet.Spec.Template.Spec.Containers)
		require.NotEmpty(t, statefulSet.Spec.Template.Spec.Volumes)

		require.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].Env, expectedEnvVar)
		require.Contains(t, statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts, expectedVolumeMount)
		require.Contains(t, statefulSet.Spec.Template.Spec.Volumes, expectedAutoAgCertVolume)
	})
}

func TestAppArmorAnnotationHandling(t *testing.T) {
	const appArmorAnnotationKey = corev1.DeprecatedAppArmorBetaContainerAnnotationKeyPrefix + containerName

	getStatefulSet := func(t *testing.T) *appsv1.StatefulSet {
		t.Helper()

		dk := getTestDynakube()
		dk.Spec.Templates.ExtensionExecutionController.Annotations = map[string]string{appArmorAnnotationKey: corev1.DeprecatedAppArmorBetaProfileRuntimeDefault}
		clt := fake.NewClient(dk)

		tlsSecret := getTLSSecret(dk.Extensions().GetTLSSecretName(), dk.Namespace, "super-cert", "super-key")
		require.NoError(t, clt.Create(t.Context(), tlsSecret))

		require.NoError(t, NewReconciler(clt, clt).Reconcile(t.Context(), nil, dk))
		sts := &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, sts))

		return sts
	}

	t.Run("apparmor annotation present in 1.30", func(t *testing.T) {
		t.Cleanup(version.DisableCacheForTest(30))

		sts := getStatefulSet(t)
		require.Len(t, sts.Spec.Template.Spec.Containers, 1)
		require.NotNil(t, sts.Spec.Template.Spec.Containers[0].SecurityContext)
		assert.Nil(t, sts.Spec.Template.Spec.Containers[0].SecurityContext.AppArmorProfile)
		assert.Contains(t, sts.Spec.Template.Annotations, appArmorAnnotationKey)
	})

	t.Run("apparmor annotation absent in 1.31", func(t *testing.T) {
		t.Cleanup(version.DisableCacheForTest(31))

		sts := getStatefulSet(t)
		require.Len(t, sts.Spec.Template.Spec.Containers, 1)
		require.NotNil(t, sts.Spec.Template.Spec.Containers[0].SecurityContext)
		assert.NotNil(t, sts.Spec.Template.Spec.Containers[0].SecurityContext.AppArmorProfile)
		assert.NotContains(t, sts.Spec.Template.Annotations, appArmorAnnotationKey)
	})
}

func TestPublicRegistryImage(t *testing.T) {
	expectedImageURI := "my-public-registry:5000/my-test-repo:my-test-tag"
	getStatefulset := func(t *testing.T, dk *dynakube.DynaKube) *appsv1.StatefulSet {
		t.Cleanup(version.DisableCacheForTest(123))
		t.Helper()
		mockK8sClient := fake.NewClient(dk)
		mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

		imageClient := imageclientmock.NewClient(t)
		imageClient.EXPECT().GetComponentLatestInfo(mock.MatchedBy(func(context.Context) bool { return true }), dtimage.EEC, "").Return(&dtimage.Info{URI: expectedImageURI}, nil)

		err := NewReconciler(mockK8sClient, mockK8sClient).Reconcile(t.Context(), imageClient, dk)
		require.NoError(t, err)

		statefulSet := &appsv1.StatefulSet{}
		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		return statefulSet
	}
	dk := getTestDynakube()
	dk.Spec.Templates = dynakube.TemplatesSpec{}
	dk.Annotations = map[string]string{exp.UsePublicRegistryKey: "true"}
	sts := getStatefulset(t, dk)

	require.Equal(t, expectedImageURI, sts.Spec.Template.Spec.Containers[0].Image)
	assert.Equal(t, expectedImageURI, dk.Status.Extensions.ResolvedImage)

	t.Run("template image takes precedence over public registry", func(t *testing.T) {
		t.Cleanup(version.DisableCacheForTest(123))
		templateImageURI := "my-custom-registry:5000/my-custom-repo:my-custom-tag"
		dk := getTestDynakube()
		dk.Annotations = map[string]string{exp.UsePublicRegistryKey: "true"}
		dk.Spec.Templates.ExtensionExecutionController.ImageRef = types.ImageRef{Repository: "my-custom-registry:5000/my-custom-repo", Tag: "my-custom-tag"}

		mockK8sClient := fake.NewClient(dk)
		mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

		imageClient := imageclientmock.NewClient(t)

		err := NewReconciler(mockK8sClient, mockK8sClient).Reconcile(t.Context(), imageClient, dk)
		require.NoError(t, err)

		statefulSet := &appsv1.StatefulSet{}
		err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.Extensions().GetExecutionControllerStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
		require.NoError(t, err)

		require.Equal(t, templateImageURI, statefulSet.Spec.Template.Spec.Containers[0].Image)
		assert.Equal(t, templateImageURI, dk.Status.Extensions.ResolvedImage)
	})
}
