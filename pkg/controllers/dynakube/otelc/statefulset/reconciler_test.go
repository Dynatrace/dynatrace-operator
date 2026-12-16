// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package statefulset

import (
	"context"
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/activegate"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/types"
	dtimage "github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/image"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	otelcconsts "github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/otelc/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/token"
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
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	testDynakubeName          = "dynakube"
	testNamespaceName         = "dynatrace"
	testOTelPullSecret        = "otelc-pull-secret"
	testTelemetryIngestSecret = "test-ts-secret"
	testKubeSystemUUID        = "123e4567-e89b-12d3-a456-426614174000"
	testKubernetesClusterName = "test-cluster"
	testKubernetesClusterMEID = "12345678901234567890"
	testOTelCImageRepository  = "test-repo/dynatrace-otelc"
	testOTelCImageTag         = "1.289.0"
	testFleetMgmtImageURI     = "registry.example.com/dynatrace-otelc:1.300.0"
)

func TestReconcile(t *testing.T) {
	t.Cleanup(version.DisableCacheForTest(123))
	ctx := t.Context()

	t.Run("Create and update works with minimal setup", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()

		mockK8sClient := fake.NewClient()
		mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

		tokenSecret := getTokens(dk.Tokens(), dk.Namespace)
		require.NoError(t, mockK8sClient.Create(ctx, tokenSecret))

		configMap := getConfigConfigMap(dk.Name, dk.Namespace)
		require.NoError(t, mockK8sClient.Create(ctx, configMap))

		reconciler := NewReconciler(mockK8sClient, mockK8sClient)
		err := reconciler.Reconcile(ctx, imageclientmock.NewClient(t), dk)
		require.NoError(t, err)

		condition := meta.FindStatusCondition(*dk.Conditions(), conditionType)
		oldTransitionTime := condition.LastTransitionTime
		require.NotNil(t, condition)
		require.NotEmpty(t, oldTransitionTime)
		assert.Equal(t, k8sconditions.StatefulSetCreatedReason, condition.Reason)
		assert.Equal(t, metav1.ConditionTrue, condition.Status)

		err = reconciler.Reconcile(t.Context(), imageclientmock.NewClient(t), dk)
		require.NoError(t, err)

		var sts appsv1.StatefulSet
		err = mockK8sClient.Get(ctx, client.ObjectKey{
			Name:      dk.OTelCollectorStatefulsetName(),
			Namespace: dk.Namespace,
		}, &sts)
		require.False(t, k8serrors.IsNotFound(err))
		assert.NotEmpty(t, sts)
		assert.Contains(t, sts.Annotations, hasher.AnnotationHash)
	})
	t.Run("Only runs when required, and cleans up condition + statefulset", func(t *testing.T) {
		dk := getTestDynakube()

		previousSts := &appsv1.StatefulSet{
			Name:      dk.OTelCollectorStatefulsetName(),
			Namespace: dk.Namespace}
		mockK8sClient := fake.NewClient(previousSts)
		mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

		k8sconditions.SetStatefulSetCreated(dk.Conditions(), conditionType, "this is a test")

		reconciler := NewReconciler(mockK8sClient, mockK8sClient)
		err := reconciler.Reconcile(ctx, imageclientmock.NewClient(t), dk)

		require.NoError(t, err)
		assert.Empty(t, *dk.Conditions())

		var sts appsv1.StatefulSet
		err = mockK8sClient.Get(ctx, client.ObjectKey{
			Name:      dk.OTelCollectorStatefulsetName(),
			Namespace: dk.Namespace,
		}, &sts)
		require.True(t, k8serrors.IsNotFound(err))
	})
}

func TestImageResolution(t *testing.T) {
	t.Cleanup(version.DisableCacheForTest(123))
	ctx := t.Context()
	anyCtx := mock.MatchedBy(func(context.Context) bool { return true })

	tests := []struct {
		name             string
		setupDynakube    func(*dynakube.DynaKube)
		setupImageClient func(*imageclientmock.Client)
		expectedImage    string
	}{
		{
			name: "custom imageRef is used as-is, no fleet management call",
			setupDynakube: func(dk *dynakube.DynaKube) {
				// uses default imageRef from getTestDynakubeWithTelemetryIngest
			},
			setupImageClient: func(ic *imageclientmock.Client) {
				// no expectation set — fleet management must not be called
			},
			expectedImage: testOTelCImageRepository + ":" + testOTelCImageTag,
		},
		{
			name: "no imageRef, public registry enabled — image from fleet management (default registry)",
			setupDynakube: func(dk *dynakube.DynaKube) {
				dk.Spec.Templates.OpenTelemetryCollector.ImageRef = types.ImageRef{}
				dk.Annotations = map[string]string{exp.UsePublicRegistryKey: "true"}
			},
			setupImageClient: func(ic *imageclientmock.Client) {
				ic.EXPECT().GetComponentLatestInfo(anyCtx, dtimage.OTelCollector, "").
					Return(&dtimage.Info{URI: testFleetMgmtImageURI}, nil)
			},
			expectedImage: testFleetMgmtImageURI,
		},
		{
			name: "no imageRef, public registry enabled with override — image from fleet management (override registry)",
			setupDynakube: func(dk *dynakube.DynaKube) {
				dk.Spec.Templates.OpenTelemetryCollector.ImageRef = types.ImageRef{}
				dk.Annotations = map[string]string{exp.UsePublicRegistryKey: "true"}
				dk.Spec.PublicRegistryOverride = "my.registry.example.com"
			},
			setupImageClient: func(ic *imageclientmock.Client) {
				ic.EXPECT().GetComponentLatestInfo(anyCtx, dtimage.OTelCollector, "my.registry.example.com").
					Return(&dtimage.Info{URI: testFleetMgmtImageURI}, nil)
			},
			expectedImage: testFleetMgmtImageURI,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dk := getTestDynakubeWithTelemetryIngest()
			tc.setupDynakube(dk)

			mockK8sClient := fake.NewClient()
			mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

			require.NoError(t, mockK8sClient.Create(ctx, getTokens(dk.Tokens(), dk.Namespace)))
			require.NoError(t, mockK8sClient.Create(ctx, getConfigConfigMap(dk.Name, dk.Namespace)))

			imageClient := imageclientmock.NewClient(t)
			tc.setupImageClient(imageClient)

			err := NewReconciler(mockK8sClient, mockK8sClient).Reconcile(ctx, imageClient, dk)
			require.NoError(t, err)

			var sts appsv1.StatefulSet
			err = mockK8sClient.Get(ctx, client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, &sts)
			require.NoError(t, err)
			assert.Equal(t, tc.expectedImage, sts.Spec.Template.Spec.Containers[0].Image)
			assert.Equal(t, tc.expectedImage, dk.Status.OTelCollector.ResolvedImage)
		})
	}
}

func TestDataIngestTokenHashAnnotation(t *testing.T) {
	t.Run("annotation is set when TelemetryIngest is enabled", func(t *testing.T) {
		t.Cleanup(version.DisableCacheForTest(123))

		dk := getTestDynakubeWithTelemetryIngest()
		clt := fake.NewClient(dk)

		tokenSecret := getTokens(dk.Tokens(), dk.Namespace)
		require.NoError(t, clt.Create(t.Context(), tokenSecret))

		configMap := getConfigConfigMap(dk.Name, dk.Namespace)
		require.NoError(t, clt.Create(t.Context(), configMap))

		require.NoError(t, NewReconciler(clt, clt).Reconcile(t.Context(), imageclientmock.NewClient(t), dk))

		sts := &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))

		assert.NotEmpty(t, sts.Spec.Template.Annotations[annotationDataIngestTokenSecretHash])
	})

	t.Run("annotation changes when data ingest token is rotated", func(t *testing.T) {
		t.Cleanup(version.DisableCacheForTest(123))

		dk := getTestDynakubeWithTelemetryIngest()
		clt := fake.NewClient(dk)

		tokenSecret := getTokens(dk.Tokens(), dk.Namespace)
		require.NoError(t, clt.Create(t.Context(), tokenSecret))

		configMap := getConfigConfigMap(dk.Name, dk.Namespace)
		require.NoError(t, clt.Create(t.Context(), configMap))

		reconciler := NewReconciler(clt, clt)
		require.NoError(t, reconciler.Reconcile(t.Context(), imageclientmock.NewClient(t), dk))

		sts := &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))
		originalHash := sts.Spec.Template.Annotations[annotationDataIngestTokenSecretHash]
		require.NotEmpty(t, originalHash)

		tokenSecret.Data[token.DataIngestKey] = []byte("rotated-token-value")
		require.NoError(t, clt.Update(t.Context(), tokenSecret))

		require.NoError(t, reconciler.Reconcile(t.Context(), imageclientmock.NewClient(t), dk))

		sts = &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))

		assert.NotEqual(t, originalHash, sts.Spec.Template.Annotations[annotationDataIngestTokenSecretHash])
	})
}

func TestConfigConfigMapHashAnnotation(t *testing.T) {
	t.Run("annotation is set when TelemetryIngest is enabled", func(t *testing.T) {
		t.Cleanup(version.DisableCacheForTest(123))

		dk := getTestDynakubeWithTelemetryIngest()
		clt := fake.NewClient(dk)

		tokenSecret := getTokens(dk.Tokens(), dk.Namespace)
		require.NoError(t, clt.Create(t.Context(), tokenSecret))

		configMap := getConfigConfigMap(dk.Name, dk.Namespace)
		require.NoError(t, clt.Create(t.Context(), configMap))

		imageClient := imageclientmock.NewClient(t)
		require.NoError(t, NewReconciler(clt, clt).Reconcile(t.Context(), imageClient, dk))

		sts := &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))

		assert.NotEmpty(t, sts.Spec.Template.Annotations[annotationTelemetryIngestConfigurationConfigMapHash])
	})

	t.Run("annotation changes when configmap content changes (e.g. spec.resourceAttributes update), triggering a rolling restart", func(t *testing.T) {
		t.Cleanup(version.DisableCacheForTest(123))

		dk := getTestDynakubeWithTelemetryIngest()
		clt := fake.NewClient(dk)

		tokenSecret := getTokens(dk.Tokens(), dk.Namespace)
		require.NoError(t, clt.Create(t.Context(), tokenSecret))

		configMap := getConfigConfigMap(dk.Name, dk.Namespace)
		require.NoError(t, clt.Create(t.Context(), configMap))

		reconciler := NewReconciler(clt, clt)
		imageClient := imageclientmock.NewClient(t)
		require.NoError(t, reconciler.Reconcile(t.Context(), imageClient, dk))

		sts := &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))
		originalHash := sts.Spec.Template.Annotations[annotationTelemetryIngestConfigurationConfigMapHash]
		require.NotEmpty(t, originalHash)

		configMap.Data[otelcconsts.ConfigFieldName] = "test-with-resource-attributes"
		require.NoError(t, clt.Update(t.Context(), configMap))

		require.NoError(t, reconciler.Reconcile(t.Context(), imageClient, dk))

		sts = &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))

		assert.NotEqual(t, originalHash, sts.Spec.Template.Annotations[annotationTelemetryIngestConfigurationConfigMapHash])
	})
}

func TestProxyHashAnnotation(t *testing.T) {
	t.Run("no annotation when proxy is not set", func(t *testing.T) {
		t.Cleanup(version.DisableCacheForTest(123))

		dk := getTestDynakubeWithTelemetryIngest()
		clt := fake.NewClient(dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace))

		require.NoError(t, NewReconciler(clt, clt).Reconcile(t.Context(), imageclientmock.NewClient(t), dk))

		sts := &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))

		assert.NotContains(t, sts.Spec.Template.Annotations, annotationProxyHash)
	})

	t.Run("annotation holds the hash of the proxy", func(t *testing.T) {
		t.Cleanup(version.DisableCacheForTest(123))

		const proxyURL = "http://proxy:3128"

		expectedHash, err := hasher.GenerateSecureHash(proxyURL)
		require.NoError(t, err)

		dk := getTestDynakubeWithTelemetryIngest()
		dk.Spec.Proxy = &types.ValueSource{Value: proxyURL}
		dk.Status.ProxyURLHash = expectedHash // set by the proxy reconciler
		clt := fake.NewClient(dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace))

		require.NoError(t, NewReconciler(clt, clt).Reconcile(t.Context(), imageclientmock.NewClient(t), dk))

		sts := &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))

		assert.Equal(t, expectedHash, sts.Spec.Template.Annotations[annotationProxyHash])
	})

	t.Run("no annotation when proxy is removed but stale hash remains in status", func(t *testing.T) {
		t.Cleanup(version.DisableCacheForTest(123))

		dk := getTestDynakubeWithTelemetryIngest()
		dk.Status.ProxyURLHash = "stale-hash"
		clt := fake.NewClient(dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace))

		require.NoError(t, NewReconciler(clt, clt).Reconcile(t.Context(), imageclientmock.NewClient(t), dk))

		sts := &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))

		assert.NotContains(t, sts.Spec.Template.Annotations, annotationProxyHash)
	})
}

func TestActiveGateTLSSecretHashAnnotation(t *testing.T) {
	const agTLSSecretName = "test-ag-cert"

	newDynakube := func() *dynakube.DynaKube {
		dk := getTestDynakubeWithTelemetryIngest()
		dk.Spec.ActiveGate = activegate.Spec{
			TLSSecretName: agTLSSecretName,
			Capabilities: []activegate.CapabilityDisplayName{
				activegate.DynatraceAPICapability.DisplayName,
			},
		}

		return dk
	}

	newAGSecret := func(namespace string) *corev1.Secret {
		secret := getTLSSecret(agTLSSecretName, namespace, "crt", "key")
		secret.Data[consts.TLSServerCrtDataName] = []byte("server-crt")

		return secret
	}

	t.Run("no annotation without ActiveGate", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()
		sts := getStatefulset(t, dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace))

		assert.NotContains(t, sts.Spec.Template.Annotations, annotationActiveGateTLSSecretHash)
	})

	t.Run("no annotation and no error when the secret does not exist yet", func(t *testing.T) {
		dk := newDynakube()
		sts := getStatefulset(t, dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace))

		assert.NotContains(t, sts.Spec.Template.Annotations, annotationActiveGateTLSSecretHash)
	})

	t.Run("no annotation when the secret has no server.crt", func(t *testing.T) {
		dk := newDynakube()
		agSecret := getTLSSecret(agTLSSecretName, dk.Namespace, "crt", "key")

		sts := getStatefulset(t, dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace), agSecret)

		assert.NotContains(t, sts.Spec.Template.Annotations, annotationActiveGateTLSSecretHash)
	})

	t.Run("annotation holds the SHA hash of server.crt", func(t *testing.T) {
		dk := newDynakube()
		agSecret := newAGSecret(dk.Namespace)

		expectedHash, err := hasher.GenerateSecureHash(agSecret.Data[consts.TLSServerCrtDataName])
		require.NoError(t, err)

		sts := getStatefulset(t, dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace), agSecret)

		assert.Equal(t, expectedHash, sts.Spec.Template.Annotations[annotationActiveGateTLSSecretHash])
	})

	t.Run("annotation changes only when the mounted server.crt changes", func(t *testing.T) {
		t.Cleanup(version.DisableCacheForTest(123))

		dk := newDynakube()
		agSecret := newAGSecret(dk.Namespace)
		clt := fake.NewClient(dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace), agSecret)
		reconciler := NewReconciler(clt, clt)

		require.NoError(t, reconciler.Reconcile(t.Context(), imageclientmock.NewClient(t), dk))
		sts := &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))
		originalHash := sts.Spec.Template.Annotations[annotationActiveGateTLSSecretHash]
		require.NotEmpty(t, originalHash)

		require.NoError(t, reconciler.Reconcile(t.Context(), imageclientmock.NewClient(t), dk))
		sts = &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))
		assert.Equal(t, originalHash, sts.Spec.Template.Annotations[annotationActiveGateTLSSecretHash])

		// keys that are not mounted must not cause a restart
		agSecret.Data[corev1.TLSCertKey] = []byte("rotated-crt")
		agSecret.Data[corev1.TLSPrivateKeyKey] = []byte("rotated-key")
		require.NoError(t, clt.Update(t.Context(), agSecret))

		require.NoError(t, reconciler.Reconcile(t.Context(), imageclientmock.NewClient(t), dk))
		sts = &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))
		assert.Equal(t, originalHash, sts.Spec.Template.Annotations[annotationActiveGateTLSSecretHash])

		agSecret.Data[consts.TLSServerCrtDataName] = []byte("rotated-server-crt")
		require.NoError(t, clt.Update(t.Context(), agSecret))

		require.NoError(t, reconciler.Reconcile(t.Context(), imageclientmock.NewClient(t), dk))
		sts = &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))
		assert.NotEqual(t, originalHash, sts.Spec.Template.Annotations[annotationActiveGateTLSSecretHash])
	})

	t.Run("no annotation when ActiveGate is disabled and trustedCAs are used, as the AG TLS secret is not mounted then", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()
		dk.Spec.ActiveGate = activegate.Spec{TLSSecretName: agTLSSecretName} // no capabilities -> AG disabled
		dk.Spec.TrustedCAs = "test-trusted-cas"
		agSecret := newAGSecret(dk.Namespace)

		sts := getStatefulset(t, dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace), agSecret)

		assert.NotContains(t, sts.Spec.Template.Annotations, annotationActiveGateTLSSecretHash)
	})
}

func TestTrustedCAsHashAnnotation(t *testing.T) {
	const trustedCAsName = "test-trusted-cas"

	newDynakube := func() *dynakube.DynaKube {
		dk := getTestDynakubeWithTelemetryIngest()
		dk.Spec.TrustedCAs = trustedCAsName

		return dk
	}

	newTrustedCAs := func(namespace, certs string) *corev1.ConfigMap {
		return &corev1.ConfigMap{
			Name:      trustedCAsName,
			Namespace: namespace,
			Data:      map[string]string{dynakube.TrustedCAKey: certs},
		}
	}

	t.Run("no annotation without trustedCAs", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()
		sts := getStatefulset(t, dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace))

		assert.NotContains(t, sts.Spec.Template.Annotations, annotationTrustedCAsHash)
	})

	t.Run("no annotation and no error when the configmap does not exist yet", func(t *testing.T) {
		dk := newDynakube()
		sts := getStatefulset(t, dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace))

		assert.NotContains(t, sts.Spec.Template.Annotations, annotationTrustedCAsHash)
	})

	t.Run("annotation holds the SHA hash of the trusted CAs", func(t *testing.T) {
		dk := newDynakube()

		expectedHash, err := hasher.GenerateSecureHash([]byte("ca-1"))
		require.NoError(t, err)

		sts := getStatefulset(t, dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace), newTrustedCAs(dk.Namespace, "ca-1"))

		assert.Equal(t, expectedHash, sts.Spec.Template.Annotations[annotationTrustedCAsHash])
	})

	t.Run("annotation changes only when the trusted CAs change", func(t *testing.T) {
		t.Cleanup(version.DisableCacheForTest(123))

		dk := newDynakube()
		trustedCAs := newTrustedCAs(dk.Namespace, "ca-1")
		clt := fake.NewClient(dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace), trustedCAs)
		reconciler := NewReconciler(clt, clt)

		require.NoError(t, reconciler.Reconcile(t.Context(), imageclientmock.NewClient(t), dk))
		sts := &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))
		originalHash := sts.Spec.Template.Annotations[annotationTrustedCAsHash]
		require.NotEmpty(t, originalHash)

		require.NoError(t, reconciler.Reconcile(t.Context(), imageclientmock.NewClient(t), dk))
		sts = &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))
		assert.Equal(t, originalHash, sts.Spec.Template.Annotations[annotationTrustedCAsHash])

		trustedCAs.Data[dynakube.TrustedCAKey] = "ca-2"
		require.NoError(t, clt.Update(t.Context(), trustedCAs))

		require.NoError(t, reconciler.Reconcile(t.Context(), imageclientmock.NewClient(t), dk))
		sts = &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))
		assert.NotEqual(t, originalHash, sts.Spec.Template.Annotations[annotationTrustedCAsHash])
	})

	t.Run("no annotation when ActiveGate is enabled, as trustedCAs are not mounted then", func(t *testing.T) {
		dk := newDynakube()
		dk.Spec.ActiveGate = activegate.Spec{
			Capabilities: []activegate.CapabilityDisplayName{activegate.DynatraceAPICapability.DisplayName},
		}
		sts := getStatefulset(t, dk, getTokens(dk.Tokens(), dk.Namespace), getConfigConfigMap(dk.Name, dk.Namespace), newTrustedCAs(dk.Namespace, "ca-1"))

		assert.NotContains(t, sts.Spec.Template.Annotations, annotationTrustedCAsHash)
	})
}

func TestStatefulsetBase(t *testing.T) {
	t.Run("replicas", func(t *testing.T) {
		statefulSet := getWorkload(t, getTestDynakubeWithTelemetryIngest())

		assert.Equal(t, int32(1), *statefulSet.Spec.Replicas)
	})

	t.Run("pod management policy", func(t *testing.T) {
		statefulSet := getWorkload(t, getTestDynakubeWithTelemetryIngest())

		assert.Equal(t, appsv1.ParallelPodManagement, statefulSet.Spec.PodManagementPolicy)
	})
}

func TestServiceAccountName(t *testing.T) {
	t.Run("serviceAccountName is set", func(t *testing.T) {
		statefulSet := getWorkload(t, getTestDynakubeWithTelemetryIngest())

		assert.Equal(t, serviceAccountName, statefulSet.Spec.Template.Spec.ServiceAccountName)
		assert.Equal(t, serviceAccountName, statefulSet.Spec.Template.Spec.DeprecatedServiceAccount)
	})
}

func TestTopologySpreadConstraints(t *testing.T) {
	t.Run("the default TopologySpreadConstraints", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()
		statefulSet := getWorkload(t, dk)
		appLabels := buildAppLabels(dk.Name)
		assert.Equal(t, k8stopology.MaxOnePerNode(appLabels), statefulSet.Spec.Template.Spec.TopologySpreadConstraints)
	})

	t.Run("custom TopologySpreadConstraints", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()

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

		dk.Spec.Templates.OpenTelemetryCollector.TopologySpreadConstraints = customTopologySpreadConstraints

		statefulSet := getWorkload(t, dk)

		assert.Equal(t, customTopologySpreadConstraints, statefulSet.Spec.Template.Spec.TopologySpreadConstraints)
	})
}

func TestAffinity(t *testing.T) {
	t.Run("affinity", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()
		statefulSet := getWorkload(t, dk)

		expectedAffinity := k8saffinity.NewMultiArchNodeAffinity()

		assert.Equal(t, expectedAffinity, *statefulSet.Spec.Template.Spec.Affinity)
	})
}

func TestImagePullSecrets(t *testing.T) {
	t.Setenv(k8senv.DTOperatorPullSecretEnvName, "")

	t.Run("no pull secrets when only tenant registry pull secret exists", func(t *testing.T) {
		statefulSet := getWorkload(t, getTestDynakubeWithTelemetryIngest())

		// OTel Collector does not pull from the tenant registry, so the operator-generated pull secret must not be mounted
		assert.Empty(t, statefulSet.Spec.Template.Spec.ImagePullSecrets)
	})

	t.Run("custom pull secret", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()
		dk.Spec.CustomPullSecret = testOTelPullSecret

		statefulSet := getWorkload(t, dk)

		require.Len(t, statefulSet.Spec.Template.Spec.ImagePullSecrets, 1)
		assert.Equal(t, dk.Spec.CustomPullSecret, statefulSet.Spec.Template.Spec.ImagePullSecrets[0].Name)
	})

	t.Run("does not include tenant registry pull secret even when custom pull secret is set", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()
		dk.Spec.CustomPullSecret = testOTelPullSecret

		statefulSet := getWorkload(t, dk)

		assert.NotContains(t, statefulSet.Spec.Template.Spec.ImagePullSecrets, corev1.LocalObjectReference{Name: dk.TenantRegistryPullSecretName()})
	})
}

func TestResources(t *testing.T) {
	t.Run("no resources", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()
		statefulSet := getWorkload(t, dk)

		assert.Empty(t, statefulSet.Spec.Template.Spec.Containers[0].Resources)
	})

	t.Run("custom resources", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()
		dk.Spec.Templates.ExtensionExecutionController.Resources = corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceMemory: resource.MustParse("1Gi"),
			},
		}

		statefulSet := getWorkload(t, dk)

		assert.Equal(t, dk.Spec.Templates.OpenTelemetryCollector.Resources, statefulSet.Spec.Template.Spec.Containers[0].Resources)
	})
}

func TestLabels(t *testing.T) {
	t.Run("the default labels", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()

		statefulSet := getWorkload(t, dk)

		appLabels := buildAppLabels(dk.Name)

		assert.Equal(t, appLabels.BuildLabels(), statefulSet.Labels)
		assert.Equal(t, &metav1.LabelSelector{MatchLabels: appLabels.BuildMatchLabels()}, statefulSet.Spec.Selector)
		assert.Equal(t, appLabels.BuildLabels(), statefulSet.Spec.Template.Labels)
	})

	t.Run("custom labels", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()
		customLabels := map[string]string{
			"a": "b",
		}
		dk.Spec.Templates.OpenTelemetryCollector.Labels = customLabels

		statefulSet := getWorkload(t, dk)

		appLabels := buildAppLabels(dk.Name)
		podLabels := maputils.MergeMap(customLabels, appLabels.BuildLabels())

		assert.Equal(t, appLabels.BuildLabels(), statefulSet.Labels)
		assert.Equal(t, &metav1.LabelSelector{MatchLabels: appLabels.BuildMatchLabels()}, statefulSet.Spec.Selector)
		assert.Equal(t, podLabels, statefulSet.Spec.Template.Labels)
	})
}

func TestAnnotations(t *testing.T) {
	t.Run("the default annotations", func(t *testing.T) {
		statefulSet := getWorkload(t, getTestDynakubeWithTelemetryIngest())

		assert.Len(t, statefulSet.Annotations, 1)
		require.Len(t, statefulSet.Spec.Template.Annotations, 2)
		assert.NotEmpty(t, statefulSet.Spec.Template.Annotations[annotationDataIngestTokenSecretHash])
	})

	t.Run("custom annotations", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()
		customAnnotations := map[string]string{
			"a": "b",
		}
		dk.Spec.Templates.OpenTelemetryCollector.Annotations = customAnnotations

		statefulSet := getWorkload(t, dk)

		require.Len(t, statefulSet.Annotations, 1)
		assert.Empty(t, statefulSet.Annotations["a"])
		require.Len(t, statefulSet.Spec.Template.Annotations, 3)
		assert.Equal(t, "b", statefulSet.Spec.Template.Annotations["a"])
		assert.NotEmpty(t, statefulSet.Spec.Template.Annotations[annotationDataIngestTokenSecretHash])
	})
}

func TestTolerations(t *testing.T) {
	t.Run("the default tolerations", func(t *testing.T) {
		statefulSet := getWorkload(t, getTestDynakubeWithTelemetryIngest())

		assert.Empty(t, statefulSet.Spec.Template.Spec.Tolerations)
	})

	t.Run("custom tolerations", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()

		customTolerations := []corev1.Toleration{
			{
				Key:      "a",
				Operator: corev1.TolerationOpEqual,
				Value:    "b",
				Effect:   corev1.TaintEffectNoSchedule,
			},
		}
		dk.Spec.Templates.OpenTelemetryCollector.Tolerations = customTolerations

		statefulSet := getWorkload(t, dk)

		assert.Equal(t, customTolerations, statefulSet.Spec.Template.Spec.Tolerations)
	})
}

func TestNodeSelector(t *testing.T) {
	t.Run("the default nodeSelector is empty", func(t *testing.T) {
		statefulSet := getWorkload(t, getTestDynakubeWithTelemetryIngest())

		assert.Empty(t, statefulSet.Spec.Template.Spec.NodeSelector)
	})

	t.Run("custom nodeSelector is propagated to the pod spec", func(t *testing.T) {
		dk := getTestDynakubeWithTelemetryIngest()

		customNodeSelector := map[string]string{
			"foo":                     "bar",
			"kubernetes.io/os":        "linux",
			"cloud.google.com/gke-os": "ubuntu",
		}
		dk.Spec.Templates.OpenTelemetryCollector.NodeSelector = customNodeSelector

		statefulSet := getWorkload(t, dk)

		assert.Equal(t, customNodeSelector, statefulSet.Spec.Template.Spec.NodeSelector)
	})
}

func TestSecurityContext(t *testing.T) {
	t.Run("the default securityContext is set", func(t *testing.T) {
		statefulSet := getWorkload(t, getTestDynakubeWithTelemetryIngest())

		assert.NotNil(t, statefulSet.Spec.Template.Spec.SecurityContext)
		assert.NotNil(t, statefulSet.Spec.Template.Spec.Containers[0].SecurityContext)
	})
}

func TestUpdateStrategy(t *testing.T) {
	t.Run("the default update strategy is set", func(t *testing.T) {
		statefulSet := getWorkload(t, getTestDynakubeWithTelemetryIngest())

		assert.NotNil(t, statefulSet.Spec.UpdateStrategy.RollingUpdate.Partition)
		assert.NotEmpty(t, statefulSet.Spec.UpdateStrategy.Type)
	})
}

func TestReconcileReplicas(t *testing.T) {
	tests := []struct {
		name             string
		specReplicas     *int32
		existingReplicas *int32
		expectedReplicas int32
	}{
		{
			name:             "uses explicit spec replicas over existing statefulset",
			specReplicas:     new(int32(2)),
			existingReplicas: new(int32(3)),
			expectedReplicas: int32(2),
		},
		{
			name:             "uses existing statefulset replicas when spec replicas are nil",
			specReplicas:     nil,
			existingReplicas: new(int32(2)),
			expectedReplicas: int32(2),
		},
		{
			name:             "uses default replicas when spec replicas are nil and statefulset does not exist",
			specReplicas:     nil,
			existingReplicas: nil,
			expectedReplicas: int32(1),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dk := getTestDynakubeWithTelemetryIngest()
			dk.Spec.Templates.OpenTelemetryCollector.Replicas = tc.specReplicas

			tokenSecret := getTokens(dk.Tokens(), dk.Namespace)
			configMap := getConfigConfigMap(dk.Name, dk.Namespace)

			objs := []client.Object{tokenSecret, configMap}
			if tc.existingReplicas != nil {
				objs = append(objs, &appsv1.StatefulSet{
					Name:      dk.OTelCollectorStatefulsetName(),
					Namespace: dk.Namespace,
					Spec: appsv1.StatefulSetSpec{
						Replicas: tc.existingReplicas,
						Selector: &metav1.LabelSelector{MatchLabels: buildAppLabels(dk.Name).BuildMatchLabels()},
					},
				})
			}

			sts := getStatefulset(t, dk, objs...)
			require.NotNil(t, sts.Spec.Replicas)
			assert.Equal(t, tc.expectedReplicas, *sts.Spec.Replicas)
		})
	}
}

func TestAppArmorAnnotationHandling(t *testing.T) {
	const appArmorAnnotationKey = corev1.DeprecatedAppArmorBetaContainerAnnotationKeyPrefix + containerName

	getStatefulSetWithTelemetryIngest := func(t *testing.T) *appsv1.StatefulSet {
		t.Helper()

		dk := getTestDynakubeWithTelemetryIngest()
		dk.Spec.Templates.OpenTelemetryCollector.Annotations = map[string]string{appArmorAnnotationKey: corev1.DeprecatedAppArmorBetaProfileRuntimeDefault}
		clt := fake.NewClient(dk)

		tokenSecret := getTokens(dk.Tokens(), dk.Namespace)
		require.NoError(t, clt.Create(t.Context(), tokenSecret))

		configMap := getConfigConfigMap(dk.Name, dk.Namespace)
		require.NoError(t, clt.Create(t.Context(), configMap))

		require.NoError(t, NewReconciler(clt, clt).Reconcile(t.Context(), imageclientmock.NewClient(t), dk))
		sts := &appsv1.StatefulSet{}
		require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, sts))

		return sts
	}

	t.Run("with telemetry ingest only", func(t *testing.T) {
		t.Run("apparmor annotation present in 1.30", func(t *testing.T) {
			t.Cleanup(version.DisableCacheForTest(30))

			sts := getStatefulSetWithTelemetryIngest(t)
			require.Len(t, sts.Spec.Template.Spec.Containers, 1)
			require.NotNil(t, sts.Spec.Template.Spec.Containers[0].SecurityContext)
			assert.Nil(t, sts.Spec.Template.Spec.Containers[0].SecurityContext.AppArmorProfile)
			assert.Contains(t, sts.Spec.Template.Annotations, appArmorAnnotationKey)
		})

		t.Run("apparmor annotation absent in 1.31", func(t *testing.T) {
			t.Cleanup(version.DisableCacheForTest(31))

			sts := getStatefulSetWithTelemetryIngest(t)
			require.Len(t, sts.Spec.Template.Spec.Containers, 1)
			require.NotNil(t, sts.Spec.Template.Spec.Containers[0].SecurityContext)
			assert.NotNil(t, sts.Spec.Template.Spec.Containers[0].SecurityContext.AppArmorProfile)
			assert.NotContains(t, sts.Spec.Template.Annotations, appArmorAnnotationKey)
		})
	})
}

func getTestDynakube() *dynakube.DynaKube {
	dk := &dynakube.DynaKube{
		Name:        testDynakubeName,
		Namespace:   testNamespaceName,
		Annotations: map[string]string{},
		Spec: dynakube.DynaKubeSpec{
			Templates: dynakube.TemplatesSpec{
				OpenTelemetryCollector: dynakube.OpenTelemetryCollectorSpec{
					ImageRef: types.ImageRef{
						Repository: testOTelCImageRepository,
						Tag:        testOTelCImageTag,
					},
				},
			},
		},
		Status: dynakube.DynaKubeStatus{
			KubeSystemUUID:        testKubeSystemUUID,
			KubernetesClusterMEID: testKubernetesClusterMEID,
			KubernetesClusterName: testKubernetesClusterName,
		},
	}

	return dk
}

func getStatefulset(t *testing.T, dk *dynakube.DynaKube, objs ...client.Object) *appsv1.StatefulSet {
	t.Cleanup(version.DisableCacheForTest(123))
	t.Helper()

	allObjs := append([]client.Object{dk}, objs...)
	mockK8sClient := fake.NewClient(allObjs...)
	mockK8sClient = mockTLSSecret(t, mockK8sClient, dk)

	err := NewReconciler(mockK8sClient, mockK8sClient).Reconcile(t.Context(), imageclientmock.NewClient(t), dk)
	require.NoError(t, err)

	statefulSet := &appsv1.StatefulSet{}
	err = mockK8sClient.Get(t.Context(), client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, statefulSet)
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

func getTokens(name string, namespace string) *corev1.Secret {
	return &corev1.Secret{
		Name:      name,
		Namespace: namespace,
		Data: map[string][]byte{
			token.APIKey:        []byte("test"),
			token.DataIngestKey: []byte("test"),
		},
	}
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

func getConfigConfigMap(name string, namespace string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		Name:      name + otelcconsts.TelemetryCollectorConfigmapSuffix,
		Namespace: namespace,
		Data: map[string]string{
			otelcconsts.ConfigFieldName: "test",
		},
	}
}
