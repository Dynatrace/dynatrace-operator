// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package bootstrapperconfig

import (
	"context"
	goerrors "errors"
	"testing"

	"github.com/Dynatrace/dynatrace-bootstrapper/pkg/configure/enrichment/endpoint"
	"github.com/Dynatrace/dynatrace-bootstrapper/pkg/configure/oneagent/ca"
	"github.com/Dynatrace/dynatrace-bootstrapper/pkg/configure/oneagent/curl"
	"github.com/Dynatrace/dynatrace-bootstrapper/pkg/configure/oneagent/pmc"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/activegate"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/metadataenrichment"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	oneagentclient "github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/token"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sconditions"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	dtwebhook "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator"
	oneagentclientmock "github.com/Dynatrace/dynatrace-operator/test/mocks/pkg/clients/dynatrace/oneagent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

const (
	testAPIToken = "test-api-token"

	testUUID        = "test-uuid"
	testTenantToken = "abcd"

	testHost = "test-host"

	testDynakube   = "test-dynakube"
	testNamespace  = "test-namespace"
	testNamespace2 = "test-namespace2"

	testNamespaceDynatrace = "dynatrace"

	testAPIurl = "https://" + testHost + "/e/" + testUUID + "/api"

	testPullSecret  = "test-pull-secret"
	testPullSecret2 = "test-pull-secret2"

	oldCertValue = "old-cert-value"
	oldTrustedCa = "old-trusted-ca"
)

var (
	errBootstrapperConfigSecret = goerrors.New("failed to create bootstrapper config secret")
	errBootstrapperCertsSecret  = goerrors.New("failed to create bootstrapper certs secret")
)

func TestNewSecretGenerator(t *testing.T) {
	client := fake.NewClient()
	mockDTClient := oneagentclientmock.NewClient(t)

	secretGenerator := NewSecretGenerator(client, client, mockDTClient)
	assert.NotNil(t, secretGenerator)

	assert.Equal(t, client, secretGenerator.client)
	assert.Equal(t, client, secretGenerator.apiReader)
	assert.Equal(t, mockDTClient, secretGenerator.dtClient)
}

func TestGenerateForDynakube(t *testing.T) {
	t.Run("succcessfully generate config secret for dynakube", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name:      testDynakube,
			Namespace: testNamespaceDynatrace,
			Spec: dynakube.DynaKubeSpec{
				APIURL: testAPIurl,
				OneAgent: oneagent.Spec{
					CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
				},
			},
			Status: dynakube.DynaKubeStatus{
				KubernetesClusterMEID: "KUBERNETES_CLUSTER-test",
			},
		}

		namespace := clientInjectedNamespace(testNamespace, testDynakube)

		clt := fake.NewClientWithIndex(
			dk,
			namespace,
			clientSecret(testDynakube, testNamespaceDynatrace, map[string][]byte{
				token.APIKey: []byte(testAPIToken),
			}),
			clientSecret(dk.OneAgent().GetTenantSecret(), testNamespaceDynatrace, map[string][]byte{
				"tenant-token": []byte(testTenantToken),
			}),
		)

		mockDTClient := oneagentclientmock.NewClient(t)
		mockDTClient.EXPECT().GetProcessModuleConfig(mock.Anything).Return(&oneagentclient.ProcessModuleConfig{}, nil).Once()
		mockDTClient.EXPECT().GetProcessGroupingConfig(mock.Anything, mock.Anything, "").Return(&oneagentclient.ProcessGroupConfig{}, nil).Once()

		secretGenerator := NewSecretGenerator(clt, clt, mockDTClient)
		err := secretGenerator.GenerateForDynakube(t.Context(), dk, []corev1.Namespace{*namespace})
		require.NoError(t, err)

		var secret corev1.Secret
		err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitSecretName, Namespace: testNamespace}, &secret)
		require.NoError(t, err)
		require.Equal(t, consts.BootstrapperInitSecretName, secret.Name)
		assert.NotEmpty(t, secret.Data)

		var sourceSecret corev1.Secret
		err = clt.Get(t.Context(), client.ObjectKey{Name: GetSourceConfigSecretName(dk.Name), Namespace: dk.Namespace}, &sourceSecret)
		require.NoError(t, err)

		require.Equal(t, GetSourceConfigSecretName(dk.Name), sourceSecret.Name)
		assert.Equal(t, secret.Data, sourceSecret.Data)

		c := meta.FindStatusCondition(*dk.Conditions(), ConfigConditionType)
		require.NotNil(t, c)
		assert.Equal(t, metav1.ConditionTrue, c.Status)
	})
	t.Run("successfully generate secret with fields for dynakube", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name:      testDynakube,
			Namespace: testNamespaceDynatrace,
			Annotations: map[string]string{
				exp.OAInitialConnectRetryKey: "6500",
			},
			Spec: dynakube.DynaKubeSpec{
				APIURL:     testAPIurl,
				TrustedCAs: "test-trusted-ca",
				MetadataEnrichment: metadataenrichment.Spec{
					Enabled: new(true),
				},
				OneAgent: oneagent.Spec{
					CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
				},
				ActiveGate: activegate.Spec{
					Capabilities: []activegate.CapabilityDisplayName{
						activegate.RoutingCapability.DisplayName,
					},
					TLSSecretName: "test-tls-secret-name",
				},
			},
			Status: dynakube.DynaKubeStatus{
				KubernetesClusterMEID: "KUBERNETES_CLUSTER-test",
			},
		}

		namespace := clientInjectedNamespace(testNamespace, testDynakube)

		clt := fake.NewClientWithIndex(
			dk,
			namespace,
			clientSecret(testDynakube, testNamespaceDynatrace, map[string][]byte{
				token.APIKey: []byte(testAPIToken),
			}),
			clientSecret(dk.ActiveGate().TLSSecretName, testNamespaceDynatrace, map[string][]byte{
				consts.TLSServerCrtDataName: []byte("test-cert-value"),
			}),
			clientSecret(dk.OneAgent().GetTenantSecret(), testNamespaceDynatrace, map[string][]byte{
				"tenant-token": []byte(testTenantToken),
			}),
			&corev1.ConfigMap{
				Name:      "test-trusted-ca",
				Namespace: testNamespaceDynatrace,
				Data: map[string]string{
					dynakube.TrustedCAKey: "test-trusted-ca-value",
				},
			},
		)

		mockDTClient := oneagentclientmock.NewClient(t)
		mockDTClient.EXPECT().GetProcessModuleConfig(mock.Anything).Return(&oneagentclient.ProcessModuleConfig{}, nil).Once()
		mockDTClient.EXPECT().GetProcessGroupingConfig(mock.Anything, mock.Anything, "").Return(&oneagentclient.ProcessGroupConfig{}, nil).Once()

		secretGenerator := NewSecretGenerator(clt, clt, mockDTClient)
		err := secretGenerator.GenerateForDynakube(t.Context(), dk, []corev1.Namespace{*namespace})
		require.NoError(t, err)

		var secret corev1.Secret
		err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitSecretName, Namespace: testNamespace}, &secret)
		require.NoError(t, err)
		require.NotEmpty(t, secret)
		assert.Equal(t, consts.BootstrapperInitSecretName, secret.Name)

		_, ok := secret.Data[pmc.InputFileName]
		require.True(t, ok)

		_, ok = secret.Data[curl.InputFileName]
		require.True(t, ok)

		_, ok = secret.Data[endpoint.InputFileName]
		require.True(t, ok)

		// check certs secret
		var secretCerts corev1.Secret
		err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitCertsSecretName, Namespace: testNamespace}, &secretCerts)
		require.NoError(t, err)
		require.NotEmpty(t, secretCerts)
		assert.Equal(t, consts.BootstrapperInitCertsSecretName, secretCerts.Name)

		_, ok = secretCerts.Data[ca.TrustedCertsInputFile]
		require.True(t, ok)

		_, ok = secretCerts.Data[ca.AgCertsInputFile]
		require.True(t, ok)

		var sourceSecret corev1.Secret
		err = clt.Get(t.Context(), client.ObjectKey{Name: GetSourceConfigSecretName(dk.Name), Namespace: dk.Namespace}, &sourceSecret)
		require.NoError(t, err)

		require.Equal(t, GetSourceConfigSecretName(dk.Name), sourceSecret.Name)
		assert.Equal(t, secret.Data, sourceSecret.Data)

		c := meta.FindStatusCondition(*dk.Conditions(), ConfigConditionType)
		require.NotNil(t, c)
		assert.Equal(t, metav1.ConditionTrue, c.Status)
	})
	t.Run("update secret with preexisting secret + fields", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name:      testDynakube,
			Namespace: testNamespaceDynatrace,
			Annotations: map[string]string{
				exp.OAInitialConnectRetryKey:                  "6500",
				exp.AGTLSCertificateTransferringToOneAgentKey: "false",
			},
			Spec: dynakube.DynaKubeSpec{
				APIURL: testAPIurl,
				MetadataEnrichment: metadataenrichment.Spec{
					Enabled: new(true),
				},
				OneAgent: oneagent.Spec{
					CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
				},
				ActiveGate: activegate.Spec{
					Capabilities: []activegate.CapabilityDisplayName{
						activegate.KubeMonCapability.DisplayName,
					},
				},
			},
			Status: dynakube.DynaKubeStatus{
				KubernetesClusterMEID: "KUBERNETES_CLUSTER-test",
			},
		}

		namespace := clientInjectedNamespace(testNamespace, testDynakube)

		clt := fake.NewClientWithIndex(
			dk,
			namespace,
			clientSecret(testDynakube, testNamespaceDynatrace, map[string][]byte{
				token.APIKey: []byte(testAPIToken),
			}),
			clientSecret(dk.ActiveGate().TLSSecretName, testNamespaceDynatrace, map[string][]byte{
				consts.TLSServerCrtDataName: []byte("test-cert-value"),
			}),
			clientSecret(dk.OneAgent().GetTenantSecret(), testNamespaceDynatrace, map[string][]byte{
				"tenant-token": []byte(testTenantToken),
			}),
			clientSecret(consts.BootstrapperInitSecretName, testNamespace, map[string][]byte{
				pmc.InputFileName:        nil,
				ca.TrustedCertsInputFile: []byte(oldTrustedCa),
				ca.AgCertsInputFile:      []byte(oldCertValue),
			}),
			clientSecret(GetSourceConfigSecretName(dk.Name), dk.Namespace, map[string][]byte{
				pmc.InputFileName:        nil,
				ca.TrustedCertsInputFile: []byte(oldTrustedCa),
				ca.AgCertsInputFile:      []byte(oldCertValue),
			}),
		)

		mockDTClient := oneagentclientmock.NewClient(t)
		mockDTClient.EXPECT().GetProcessModuleConfig(mock.Anything).Return(&oneagentclient.ProcessModuleConfig{}, nil).Once()
		mockDTClient.EXPECT().GetProcessGroupingConfig(mock.Anything, mock.Anything, "").Return(&oneagentclient.ProcessGroupConfig{}, nil).Once()

		secretGenerator := NewSecretGenerator(clt, clt, mockDTClient)
		err := secretGenerator.GenerateForDynakube(t.Context(), dk, []corev1.Namespace{*namespace})
		require.NoError(t, err)

		var secret corev1.Secret
		err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitSecretName, Namespace: testNamespace}, &secret)
		require.NoError(t, err)

		require.NotEmpty(t, secret)

		assert.Equal(t, consts.BootstrapperInitSecretName, secret.Name)
		_, ok := secret.Data[pmc.InputFileName]
		require.True(t, ok)

		_, ok = secret.Data[ca.TrustedCertsInputFile]
		require.False(t, ok)

		_, ok = secret.Data[ca.AgCertsInputFile]
		require.False(t, ok)

		_, ok = secret.Data[curl.InputFileName]
		require.True(t, ok)

		_, ok = secret.Data[endpoint.InputFileName]
		require.True(t, ok)

		var sourceSecret corev1.Secret
		err = clt.Get(t.Context(), client.ObjectKey{Name: GetSourceConfigSecretName(dk.Name), Namespace: dk.Namespace}, &sourceSecret)
		require.NoError(t, err)

		require.Equal(t, GetSourceConfigSecretName(dk.Name), sourceSecret.Name)
		assert.Equal(t, secret.Data, sourceSecret.Data)

		c := meta.FindStatusCondition(*dk.Conditions(), ConfigConditionType)
		require.NotNil(t, c)
		assert.Equal(t, metav1.ConditionTrue, c.Status)
	})
	t.Run("fail while generating secret for dynakube", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name:      testDynakube,
			Namespace: testNamespaceDynatrace,
			Spec: dynakube.DynaKubeSpec{
				APIURL: testAPIurl,
				OneAgent: oneagent.Spec{
					CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
				},
			},
			Status: dynakube.DynaKubeStatus{
				KubernetesClusterMEID: "KUBERNETES_CLUSTER-test",
			},
		}

		clt := fake.NewClientWithIndex(
			dk,
			clientInjectedNamespace(testNamespace, testDynakube),
			clientSecret(testDynakube, testNamespaceDynatrace, map[string][]byte{
				token.APIKey: []byte(testAPIToken),
			}),
		)

		mockDTClient := oneagentclientmock.NewClient(t)
		mockDTClient.EXPECT().GetProcessModuleConfig(mock.Anything).Return(&oneagentclient.ProcessModuleConfig{}, nil).Once()

		secretGenerator := NewSecretGenerator(clt, clt, mockDTClient)
		err := secretGenerator.GenerateForDynakube(t.Context(), dk, nil)
		require.Error(t, err)

		c := meta.FindStatusCondition(*dk.Conditions(), ConfigConditionType)
		require.NotNil(t, c)
		assert.Equal(t, metav1.ConditionFalse, c.Status)
	})
	t.Run("continue if error occurs while generating secret for dynakube", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name:      testDynakube,
			Namespace: testNamespaceDynatrace,
			Annotations: map[string]string{
				exp.OAInitialConnectRetryKey: "6500",
			},
			Spec: dynakube.DynaKubeSpec{
				APIURL:     testAPIurl,
				TrustedCAs: "test-trusted-ca",
				MetadataEnrichment: metadataenrichment.Spec{
					Enabled: new(true),
				},
				OneAgent: oneagent.Spec{
					CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
				},
				ActiveGate: activegate.Spec{
					Capabilities: []activegate.CapabilityDisplayName{
						activegate.KubeMonCapability.DisplayName,
					},
					TLSSecretName: "test-tls-secret-name",
				},
			},
			Status: dynakube.DynaKubeStatus{
				KubernetesClusterMEID: "KUBERNETES_CLUSTER-test",
			},
		}

		namespace := clientInjectedNamespace(testNamespace, testDynakube)
		failClient := createFailClient(
			dk,
			namespace,
			clientSecret(testDynakube, testNamespaceDynatrace, map[string][]byte{
				token.APIKey: []byte(testAPIToken),
			}),
			clientSecret(dk.ActiveGate().TLSSecretName, testNamespaceDynatrace, map[string][]byte{
				consts.TLSServerCrtDataName: []byte("test-cert-value"),
			}),
			clientSecret(dk.OneAgent().GetTenantSecret(), testNamespaceDynatrace, map[string][]byte{
				"tenant-token": []byte(testTenantToken),
			}),
			&corev1.ConfigMap{
				Name:      "test-trusted-ca",
				Namespace: testNamespaceDynatrace,
				Data: map[string]string{
					dynakube.TrustedCAKey: "test-trusted-ca-value",
				},
			},
		)

		mockDTClient := oneagentclientmock.NewClient(t)
		mockDTClient.EXPECT().GetProcessModuleConfig(mock.Anything).Return(&oneagentclient.ProcessModuleConfig{}, nil).Once()
		mockDTClient.EXPECT().GetProcessGroupingConfig(mock.Anything, mock.Anything, "").Return(&oneagentclient.ProcessGroupConfig{}, nil).Once()

		secretGenerator := NewSecretGenerator(failClient, failClient, mockDTClient)
		err := secretGenerator.GenerateForDynakube(t.Context(), dk, []corev1.Namespace{*namespace})
		require.Error(t, err)

		for _, e := range []error{errBootstrapperConfigSecret, errBootstrapperCertsSecret} {
			assert.ErrorIs(t, err, e)
		}
	})
	t.Run("successfully generate bootstrapper certs secret even if config creation fails", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name:      testDynakube,
			Namespace: testNamespaceDynatrace,
			Annotations: map[string]string{
				exp.OAInitialConnectRetryKey: "6500",
			},
			Spec: dynakube.DynaKubeSpec{
				APIURL:     testAPIurl,
				TrustedCAs: "test-trusted-ca",
				MetadataEnrichment: metadataenrichment.Spec{
					Enabled: new(true),
				},
				OneAgent: oneagent.Spec{
					CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
				},
				ActiveGate: activegate.Spec{
					Capabilities: []activegate.CapabilityDisplayName{
						activegate.KubeMonCapability.DisplayName,
					},
					TLSSecretName: "test-tls-secret-name",
				},
			},
			Status: dynakube.DynaKubeStatus{
				KubernetesClusterMEID: "KUBERNETES_CLUSTER-test",
			},
		}

		namespace := clientInjectedNamespace(testNamespace, testDynakube)

		failClient := createConfigFailClient(dk,
			namespace,
			clientSecret(testDynakube, testNamespaceDynatrace, map[string][]byte{
				token.APIKey: []byte(testAPIToken),
			}),
			clientSecret(dk.ActiveGate().TLSSecretName, testNamespaceDynatrace, map[string][]byte{
				consts.TLSServerCrtDataName: []byte("test-cert-value"),
			}),
			clientSecret(dk.OneAgent().GetTenantSecret(), testNamespaceDynatrace, map[string][]byte{
				"tenant-token": []byte(testTenantToken),
			}),
			&corev1.ConfigMap{
				Name:      "test-trusted-ca",
				Namespace: testNamespaceDynatrace,
				Data: map[string]string{
					dynakube.TrustedCAKey: "test-trusted-ca-value",
				},
			})

		mockDTClient := oneagentclientmock.NewClient(t)
		mockDTClient.EXPECT().GetProcessModuleConfig(mock.Anything).Return(&oneagentclient.ProcessModuleConfig{}, nil).Once()
		mockDTClient.EXPECT().GetProcessGroupingConfig(mock.Anything, mock.Anything, "").Return(&oneagentclient.ProcessGroupConfig{}, nil).Once()

		secretGenerator := NewSecretGenerator(failClient, failClient, mockDTClient)
		err := secretGenerator.GenerateForDynakube(t.Context(), dk, []corev1.Namespace{*namespace})
		require.Error(t, err)
		require.ErrorIs(t, err, errBootstrapperConfigSecret)

		var secretConfig corev1.Secret
		err = failClient.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitSecretName, Namespace: testNamespace}, &secretConfig)
		require.Error(t, err)

		var secretCerts corev1.Secret
		err = failClient.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitCertsSecretName, Namespace: testNamespace}, &secretCerts)
		require.NoError(t, err)
		assert.NotEmpty(t, secretCerts.Data)
	})
}

func TestGenerateForDynakubeWithAutomaticAGTLSCertificateDisabled(t *testing.T) {
	t.Run("successfully generate secret with fields for dynakube but without AG cert if FF used", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name:      testDynakube,
			Namespace: testNamespaceDynatrace,
			Annotations: map[string]string{
				exp.OAInitialConnectRetryKey:                  "6500",
				exp.AGTLSCertificateTransferringToOneAgentKey: "false",
			},
			Spec: dynakube.DynaKubeSpec{
				APIURL:     testAPIurl,
				TrustedCAs: "test-trusted-ca",
				MetadataEnrichment: metadataenrichment.Spec{
					Enabled: new(true),
				},
				OneAgent: oneagent.Spec{
					CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
				},
				ActiveGate: activegate.Spec{
					Capabilities: []activegate.CapabilityDisplayName{
						activegate.RoutingCapability.DisplayName,
					},
					TLSSecretName: "test-tls-secret-name",
				},
			},
			Status: dynakube.DynaKubeStatus{
				KubernetesClusterMEID: "KUBERNETES_CLUSTER-test",
			},
		}

		namespace := clientInjectedNamespace(testNamespace, testDynakube)

		clt := fake.NewClientWithIndex(
			dk,
			namespace,
			clientSecret(testDynakube, testNamespaceDynatrace, map[string][]byte{
				token.APIKey: []byte(testAPIToken),
			}),
			clientSecret(dk.ActiveGate().TLSSecretName, testNamespaceDynatrace, map[string][]byte{
				consts.TLSServerCrtDataName: []byte("test-cert-value"),
			}),
			clientSecret(dk.OneAgent().GetTenantSecret(), testNamespaceDynatrace, map[string][]byte{
				"tenant-token": []byte(testTenantToken),
			}),
			&corev1.ConfigMap{
				Name:      "test-trusted-ca",
				Namespace: testNamespaceDynatrace,
				Data: map[string]string{
					dynakube.TrustedCAKey: "test-trusted-ca-value",
				},
			},
		)

		mockDTClient := oneagentclientmock.NewClient(t)
		mockDTClient.EXPECT().GetProcessModuleConfig(mock.Anything).Return(&oneagentclient.ProcessModuleConfig{}, nil).Once()
		mockDTClient.EXPECT().GetProcessGroupingConfig(mock.Anything, mock.Anything, "").Return(&oneagentclient.ProcessGroupConfig{}, nil).Once()

		secretGenerator := NewSecretGenerator(clt, clt, mockDTClient)
		err := secretGenerator.GenerateForDynakube(t.Context(), dk, []corev1.Namespace{*namespace})
		require.NoError(t, err)

		var secret corev1.Secret
		err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitSecretName, Namespace: testNamespace}, &secret)
		require.NoError(t, err)
		require.NotEmpty(t, secret)
		assert.Equal(t, consts.BootstrapperInitSecretName, secret.Name)

		_, ok := secret.Data[pmc.InputFileName]
		require.True(t, ok)

		_, ok = secret.Data[curl.InputFileName]
		require.True(t, ok)

		_, ok = secret.Data[endpoint.InputFileName]
		require.True(t, ok)

		// check certs secret
		var secretCerts corev1.Secret
		err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitCertsSecretName, Namespace: testNamespace}, &secretCerts)
		require.NoError(t, err)
		require.NotEmpty(t, secretCerts)
		assert.Equal(t, consts.BootstrapperInitCertsSecretName, secretCerts.Name)

		_, ok = secretCerts.Data[ca.TrustedCertsInputFile]
		require.True(t, ok)

		_, ok = secretCerts.Data[ca.AgCertsInputFile]
		require.False(t, ok)

		var sourceSecret corev1.Secret
		err = clt.Get(t.Context(), client.ObjectKey{Name: GetSourceConfigSecretName(dk.Name), Namespace: dk.Namespace}, &sourceSecret)
		require.NoError(t, err)

		require.Equal(t, GetSourceConfigSecretName(dk.Name), sourceSecret.Name)
		assert.Equal(t, secret.Data, sourceSecret.Data)

		c := meta.FindStatusCondition(*dk.Conditions(), ConfigConditionType)
		require.NotNil(t, c)
		assert.Equal(t, metav1.ConditionTrue, c.Status)
	})
}

func TestGenerateForDynakubeHostMonitoring(t *testing.T) {
	t.Run("source secret created with declarative.cbor, no app-namespace secrets", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name:      testDynakube,
			Namespace: testNamespaceDynatrace,
			Spec: dynakube.DynaKubeSpec{
				APIURL: testAPIurl,
				OneAgent: oneagent.Spec{
					HostMonitoring: &oneagent.HostInjectSpec{},
				},
			},
			Status: dynakube.DynaKubeStatus{
				KubernetesClusterMEID: "KUBERNETES_CLUSTER-test",
			},
		}

		clt := fake.NewClientWithIndex(dk)

		mockDTClient := oneagentclientmock.NewClient(t)
		mockDTClient.EXPECT().GetProcessGroupingConfig(mock.Anything, mock.Anything, "").
			Return(&oneagentclient.ProcessGroupConfig{Data: []byte("cbor")}, nil).Once()

		secretGenerator := NewSecretGenerator(clt, clt, mockDTClient)
		err := secretGenerator.GenerateForDynakube(t.Context(), dk, nil)
		require.NoError(t, err)

		var sourceSecret corev1.Secret
		err = clt.Get(t.Context(), client.ObjectKey{Name: GetSourceConfigSecretName(dk.Name), Namespace: dk.Namespace}, &sourceSecret)
		require.NoError(t, err)
		assert.Equal(t, GetSourceConfigSecretName(dk.Name), sourceSecret.Name)
		assert.NotEmpty(t, sourceSecret.Data[DeclarativeInputFileName])

		var appNSSecret corev1.Secret
		err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitSecretName, Namespace: testNamespace}, &appNSSecret)
		assert.True(t, errors.IsNotFound(err), "no init secret should be created in app namespaces for hostMonitoring")
	})
}

func TestNeedsPGC(t *testing.T) {
	tests := []struct {
		name     string
		spec     oneagent.Spec
		expected bool
	}{
		{name: "HostMonitoring", spec: oneagent.Spec{HostMonitoring: &oneagent.HostInjectSpec{}}, expected: true},
		{name: "CloudNativeFullStack", spec: oneagent.Spec{CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{}}, expected: true},
		{name: "ApplicationMonitoring", spec: oneagent.Spec{ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{}}, expected: true},
		{name: "ClassicFullStack", spec: oneagent.Spec{ClassicFullStack: &oneagent.HostInjectSpec{}}, expected: false},
		{name: "none", spec: oneagent.Spec{}, expected: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dk := &dynakube.DynaKube{Spec: dynakube.DynaKubeSpec{OneAgent: test.spec}}
			assert.Equal(t, test.expected, NeedsPGC(dk))
		})
	}
}

func TestCustomPullSecret(t *testing.T) {
	testCase := []struct {
		name                          string
		ffEnabled                     bool
		customPullSecretsPresent      bool // custom pull secret
		bootstrapperPullSecretCreated bool
	}{
		{
			name:                          "ff disabled, no custom pull secrets",
			ffEnabled:                     false,
			customPullSecretsPresent:      false,
			bootstrapperPullSecretCreated: false,
		},
		{
			name:                          "ff enabled, no custom pull secrets",
			ffEnabled:                     true,
			customPullSecretsPresent:      false,
			bootstrapperPullSecretCreated: false,
		},
		{
			name:                          "ff enabled, custom pull secrets",
			ffEnabled:                     true,
			customPullSecretsPresent:      true,
			bootstrapperPullSecretCreated: true,
		},
		{
			name:                          "ff disabled, custom pull secrets",
			ffEnabled:                     false,
			customPullSecretsPresent:      true,
			bootstrapperPullSecretCreated: false,
		},
	}

	for _, tc := range testCase {
		t.Run(tc.name, func(t *testing.T) {
			dk := &dynakube.DynaKube{
				Name:      testDynakube,
				Namespace: testNamespaceDynatrace,
				Spec: dynakube.DynaKubeSpec{
					APIURL: testAPIurl,
					OneAgent: oneagent.Spec{
						CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
					},
				},
				Status: dynakube.DynaKubeStatus{
					KubernetesClusterMEID: "KUBERNETES_CLUSTER-test",
				},
			}
			if tc.ffEnabled {
				dk.Annotations = map[string]string{
					exp.InjectionPullSecretReplicationKey: "true",
				}
			}

			namespace := clientInjectedNamespace(testNamespace, testDynakube)
			namespace2 := clientInjectedNamespace(testNamespace2, testDynakube)

			objects := []client.Object{
				dk,
				namespace,
				namespace2,
				clientSecret(testDynakube, testNamespaceDynatrace, map[string][]byte{
					token.APIKey: []byte(testAPIToken),
				}),
				clientSecret(dk.OneAgent().GetTenantSecret(), testNamespaceDynatrace, map[string][]byte{
					"tenant-token": []byte(testTenantToken),
				}),
			}

			if tc.customPullSecretsPresent {
				dk.Spec.CustomPullSecret = testPullSecret
				t.Setenv(k8senv.DTOperatorPullSecretEnvName, testPullSecret2)

				objects = append(objects, clientSecret(testPullSecret, testNamespaceDynatrace, map[string][]byte{
					corev1.DockerConfigJsonKey: []byte("{\"auths\":{\"registry\":{\"username\":\"test\",\"password\":\"test\",\"auth\":\"abc\"}}}"),
				}))
				objects = append(objects, clientSecret(testPullSecret2, testNamespaceDynatrace, map[string][]byte{
					corev1.DockerConfigJsonKey: []byte("{\"auths\":{\"registry2\":{\"username\":\"test\",\"password\":\"test\",\"auth\":\"abc\"}}}"),
				}))
			}

			clt := fake.NewClientWithIndex(objects...)

			mockDTClient := oneagentclientmock.NewClient(t)
			mockDTClient.EXPECT().GetProcessModuleConfig(mock.Anything).Return(&oneagentclient.ProcessModuleConfig{}, nil).Once()
			mockDTClient.EXPECT().GetProcessGroupingConfig(mock.Anything, mock.Anything, "").Return(&oneagentclient.ProcessGroupConfig{}, nil).Once()

			secretGenerator := NewSecretGenerator(clt, clt, mockDTClient)
			err := secretGenerator.GenerateForDynakube(t.Context(), dk, []corev1.Namespace{*namespace, *namespace2})
			require.NoError(t, err)

			var secret corev1.Secret
			err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperPullSecretName, Namespace: testNamespace}, &secret)
			if tc.bootstrapperPullSecretCreated {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}

			err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperPullSecretName, Namespace: testNamespace2}, &secret)
			if tc.bootstrapperPullSecretCreated {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}

			c := meta.FindStatusCondition(*dk.Conditions(), PullSecretConditionType)
			if tc.bootstrapperPullSecretCreated {
				require.NotNil(t, c)
			} else {
				require.Nil(t, c)
			}
		})
	}
}

func TestCustomPullSecretCleanupNoCustomPullSecret(t *testing.T) {
	dk := &dynakube.DynaKube{
		Annotations: map[string]string{
			exp.InjectionPullSecretReplicationKey: "true",
		},
		Name:      testDynakube,
		Namespace: testNamespaceDynatrace,
		Spec: dynakube.DynaKubeSpec{
			APIURL: testAPIurl,
			OneAgent: oneagent.Spec{
				CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
			},
		},
		Status: dynakube.DynaKubeStatus{
			KubernetesClusterMEID: "KUBERNETES_CLUSTER-test",
		},
	}
	k8sconditions.SetSecretCreatedOrUpdated(dk.Conditions(), PullSecretConditionType, GetSourceConfigSecretName(dk.Name))

	namespace := clientInjectedNamespace(testNamespace, testDynakube)
	namespace2 := clientInjectedNamespace(testNamespace2, testDynakube)

	objects := []client.Object{
		dk,
		namespace,
		namespace2,
		clientSecret(testDynakube, testNamespaceDynatrace, map[string][]byte{
			token.APIKey: []byte(testAPIToken),
		}),
		clientSecret(dk.OneAgent().GetTenantSecret(), testNamespaceDynatrace, map[string][]byte{
			"tenant-token": []byte(testTenantToken),
		}),
		clientSecret(consts.BootstrapperPullSecretName, testNamespace, map[string][]byte{
			corev1.DockerConfigJsonKey: []byte("{\"auths\":{\"registry\":{\"username\":\"test\",\"password\":\"test\",\"auth\":\"abc\"}}}"),
		}),
		clientSecret(consts.BootstrapperPullSecretName, testNamespace2, map[string][]byte{
			corev1.DockerConfigJsonKey: []byte("{\"auths\":{\"registry2\":{\"username\":\"test\",\"password\":\"test\",\"auth\":\"abc\"}}}"),
		}),
	}

	clt := fake.NewClientWithIndex(objects...)

	mockDTClient := oneagentclientmock.NewClient(t)
	mockDTClient.EXPECT().GetProcessModuleConfig(mock.Anything).Return(&oneagentclient.ProcessModuleConfig{}, nil).Once()
	mockDTClient.EXPECT().GetProcessGroupingConfig(mock.Anything, mock.Anything, "").Return(&oneagentclient.ProcessGroupConfig{}, nil).Once()

	secretGenerator := NewSecretGenerator(clt, clt, mockDTClient)
	err := secretGenerator.GenerateForDynakube(t.Context(), dk, []corev1.Namespace{*namespace, *namespace2})
	require.NoError(t, err)

	var secret corev1.Secret
	err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperPullSecretName, Namespace: testNamespace}, &secret)
	require.Error(t, err)

	err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperPullSecretName, Namespace: testNamespace2}, &secret)
	require.Error(t, err)

	c := meta.FindStatusCondition(*dk.Conditions(), PullSecretConditionType)
	require.Nil(t, c)
}

func TestCustomPullSecretCleanupFFDisabled(t *testing.T) {
	dk := &dynakube.DynaKube{
		Name:      testDynakube,
		Namespace: testNamespaceDynatrace,
		Spec: dynakube.DynaKubeSpec{
			APIURL: testAPIurl,
			OneAgent: oneagent.Spec{
				CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
			},
		},
		Status: dynakube.DynaKubeStatus{
			KubernetesClusterMEID: "KUBERNETES_CLUSTER-test",
		},
	}
	k8sconditions.SetSecretCreatedOrUpdated(dk.Conditions(), PullSecretConditionType, GetSourceConfigSecretName(dk.Name))

	namespace := clientInjectedNamespace(testNamespace, testDynakube)
	namespace2 := clientInjectedNamespace(testNamespace2, testDynakube)

	objects := []client.Object{
		dk,
		namespace,
		namespace2,
		clientSecret(testDynakube, testNamespaceDynatrace, map[string][]byte{
			token.APIKey: []byte(testAPIToken),
		}),
		clientSecret(dk.OneAgent().GetTenantSecret(), testNamespaceDynatrace, map[string][]byte{
			"tenant-token": []byte(testTenantToken),
		}),
		clientSecret(consts.BootstrapperPullSecretName, testNamespace, map[string][]byte{
			corev1.DockerConfigJsonKey: []byte("{\"auths\":{\"registry\":{\"username\":\"test\",\"password\":\"test\",\"auth\":\"abc\"}}}"),
		}),
		clientSecret(consts.BootstrapperPullSecretName, testNamespace2, map[string][]byte{
			corev1.DockerConfigJsonKey: []byte("{\"auths\":{\"registry2\":{\"username\":\"test\",\"password\":\"test\",\"auth\":\"abc\"}}}"),
		}),
	}

	clt := fake.NewClientWithIndex(objects...)

	mockDTClient := oneagentclientmock.NewClient(t)
	mockDTClient.EXPECT().GetProcessModuleConfig(mock.Anything).Return(&oneagentclient.ProcessModuleConfig{}, nil).Once()
	mockDTClient.EXPECT().GetProcessGroupingConfig(mock.Anything, mock.Anything, "").Return(&oneagentclient.ProcessGroupConfig{}, nil).Once()

	secretGenerator := NewSecretGenerator(clt, clt, mockDTClient)
	err := secretGenerator.GenerateForDynakube(t.Context(), dk, []corev1.Namespace{*namespace, *namespace2})
	require.NoError(t, err)

	var secret corev1.Secret
	err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperPullSecretName, Namespace: testNamespace}, &secret)
	require.Error(t, err)

	err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperPullSecretName, Namespace: testNamespace2}, &secret)
	require.Error(t, err)

	c := meta.FindStatusCondition(*dk.Conditions(), PullSecretConditionType)
	require.Nil(t, c)
}

func TestCleanup(t *testing.T) {
	dk := &dynakube.DynaKube{
		Name:      testDynakube,
		Namespace: testNamespaceDynatrace,
		Spec: dynakube.DynaKubeSpec{
			APIURL: testAPIurl,
		},
		Status: dynakube.DynaKubeStatus{
			Conditions: []metav1.Condition{
				{Type: ConfigConditionType},
				{Type: "other"},
			},
		},
	}

	clt := fake.NewClientWithIndex(
		dk,
		clientInjectedNamespace(testNamespace, testDynakube),
		clientSecret(testDynakube, testNamespaceDynatrace, map[string][]byte{
			token.APIKey: []byte(testAPIToken),
		}),
		clientSecret(dk.OneAgent().GetTenantSecret(), testNamespaceDynatrace, map[string][]byte{
			"tenant-token": []byte(testTenantToken),
		}),
		clientSecret(consts.BootstrapperInitSecretName, testNamespace, nil),
		clientSecret(consts.BootstrapperInitSecretName, testNamespace2, nil),
		clientSecret(GetSourceConfigSecretName(dk.Name), dk.Namespace, nil),
	)
	namespaces := []corev1.Namespace{
		{Name: testNamespace},
		{Name: testNamespace2},
	}

	var secretNS1 corev1.Secret
	err := clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitSecretName, Namespace: testNamespace}, &secretNS1)
	require.NoError(t, err)

	require.NotEmpty(t, secretNS1)
	assert.Equal(t, consts.BootstrapperInitSecretName, secretNS1.Name)

	var secretNS2 corev1.Secret
	err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitSecretName, Namespace: testNamespace}, &secretNS2)
	require.NoError(t, err)

	require.NotEmpty(t, secretNS2)
	assert.Equal(t, consts.BootstrapperInitSecretName, secretNS2.Name)

	err = Cleanup(t.Context(), clt, clt, namespaces, dk)
	require.NoError(t, err)

	var deleted corev1.Secret
	err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitSecretName, Namespace: testNamespace}, &deleted)
	require.Error(t, err)
	assert.True(t, errors.IsNotFound(err))

	err = clt.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitSecretName, Namespace: testNamespace2}, &deleted)
	require.Error(t, err)
	assert.True(t, errors.IsNotFound(err))

	err = clt.Get(t.Context(), client.ObjectKey{Name: GetSourceConfigSecretName(dk.Name), Namespace: dk.Namespace}, &deleted)
	require.Error(t, err)
	assert.True(t, errors.IsNotFound(err))
	require.Nil(t, meta.FindStatusCondition(*dk.Conditions(), ConfigConditionType))
}

func clientSecret(secretName string, namespaceName string, data map[string][]byte) *corev1.Secret {
	return &corev1.Secret{
		APIVersion: "core/v1",
		Kind:       "Secret",
		Name:       secretName,
		Namespace:  namespaceName,
		Data:       data,
	}
}

func clientInjectedNamespace(namespaceName string, dynakubeName string) *corev1.Namespace {
	return &corev1.Namespace{
		APIVersion: "corev1",
		Kind:       "Namespace",
		Name:       namespaceName,
		Labels: map[string]string{
			dtwebhook.InjectionInstanceLabel: dynakubeName,
		},
	}
}

func createFailClient(objs ...client.Object) client.Client {
	return fake.NewClientWithInterceptorsAndIndex(interceptor.Funcs{
		Create: func(ctx context.Context, client client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if obj.GetName() == consts.BootstrapperInitSecretName {
				return errBootstrapperConfigSecret
			}
			if obj.GetName() == consts.BootstrapperInitCertsSecretName {
				return errBootstrapperCertsSecret
			}

			return client.Create(ctx, obj, opts...)
		},
		Update: func(ctx context.Context, client client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if obj.GetName() == consts.BootstrapperInitSecretName {
				return errBootstrapperConfigSecret
			}
			if obj.GetName() == consts.BootstrapperInitCertsSecretName {
				return errBootstrapperCertsSecret
			}

			return client.Update(ctx, obj, opts...)
		},
	}, objs...)
}

func createConfigFailClient(objs ...client.Object) client.Client {
	return fake.NewClientWithInterceptorsAndIndex(interceptor.Funcs{
		Create: func(ctx context.Context, client client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if obj.GetName() == consts.BootstrapperInitSecretName {
				return errBootstrapperConfigSecret
			}

			return client.Create(ctx, obj, opts...)
		},
		Update: func(ctx context.Context, client client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if obj.GetName() == consts.BootstrapperInitSecretName {
				return errBootstrapperConfigSecret
			}

			return client.Update(ctx, obj, opts...)
		},
	}, objs...)
}
