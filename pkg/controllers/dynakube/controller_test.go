// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package dynakube

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/activegate"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/kubemon"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/status"
	apitypes "github.com/Dynatrace/dynatrace-operator/pkg/api/types"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/core"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/image"
	oaclient "github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/settings"
	tokenclient "github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/token"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/k8sentity"
	kubemonconnectioninfo "github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/kubemon/connectioninfo"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/token"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/certificates"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/dttoken"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sconditions"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8slabel"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8scrd"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8sstatefulset"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/tenant/optionalscope"
	dtwebhook "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator"
	settingsmock "github.com/Dynatrace/dynatrace-operator/test/mocks/pkg/clients/dynatrace/settings"
	tokenclientmock "github.com/Dynatrace/dynatrace-operator/test/mocks/pkg/clients/dynatrace/token"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-api/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const (
	testAPIToken  = "test-api-token"
	testUUID      = "test-uuid"
	testHost      = "test-host"
	testName      = "test-name"
	testNamespace = "test-namespace"
	testAPIURL    = "https://" + testHost + "/e/" + testUUID + "/api"
	testMessage   = "test-message"
)

var (
	anyCtx      = mock.MatchedBy(func(context.Context) bool { return true })
	anyDynaKube = mock.MatchedBy(func(*dynakube.DynaKube) bool { return true })
)

func TestGetDynakubeOrCleanup(t *testing.T) {
	ctx := t.Context()
	request := reconcile.Request{
		Name: "dynakube-test", Namespace: "dynatrace",
	}

	t.Run("dynakube doesn't exist => unmap namespace", func(t *testing.T) {
		markedNamespace := &corev1.Namespace{
			Name: "app-namespace",
			Labels: map[string]string{
				dtwebhook.InjectionInstanceLabel: request.Name,
			},
		}
		fakeClient := fake.NewClientWithIndex(markedNamespace, createCRD(t))
		controller := &Controller{
			client:    fakeClient,
			apiReader: fakeClient,
		}

		dk, err := controller.getDynakubeOrCleanup(ctx, request.Name, request.Namespace)
		require.NoError(t, err)
		assert.Nil(t, dk)

		unmarkedNamespace := &corev1.Namespace{}
		err = fakeClient.Get(t.Context(), types.NamespacedName{Name: markedNamespace.Name}, unmarkedNamespace)
		require.NoError(t, err)
		assert.Empty(t, unmarkedNamespace.Labels)
	})

	t.Run("dynakube exists => return dynakube", func(t *testing.T) {
		expectedDynakube := &dynakube.DynaKube{
			Name:      request.Name,
			Namespace: request.Namespace,
			Spec:      dynakube.DynaKubeSpec{APIURL: "this-is-an-api-url"},
		}
		fakeClient := fake.NewClientWithIndex(expectedDynakube, createCRD(t))
		controller := &Controller{
			client:    fakeClient,
			apiReader: fakeClient,
		}

		dk, err := controller.getDynakubeOrCleanup(ctx, request.Name, request.Namespace)
		require.NoError(t, err)
		assert.Equal(t, expectedDynakube.Name, dk.Name)
		assert.Equal(t, expectedDynakube.Namespace, dk.Namespace)
		assert.Equal(t, expectedDynakube.APIURL(), dk.APIURL())
	})
}

func TestMinimalRequest(t *testing.T) {
	t.Run("Create works with minimal setup", func(t *testing.T) {
		controller := &Controller{
			client:    fake.NewClient(),
			apiReader: fake.NewClient(createCRD(t)),
		}
		_, err := controller.Reconcile(t.Context(), reconcile.Request{})

		require.NoError(t, err)
	})

	t.Run("reconcile fails with faulty client", func(t *testing.T) {
		controller := &Controller{
			client:    errorClient{},
			apiReader: errorClient{},
		}

		_, err := controller.Reconcile(t.Context(), reconcile.Request{})

		require.Error(t, err)
	})
}

func TestHandleError(t *testing.T) {
	ctx := t.Context()
	dynakubeBase := &dynakube.DynaKube{
		Name:      "this-is-a-name",
		Namespace: "dynatrace",
		Spec:      dynakube.DynaKubeSpec{APIURL: "this-is-an-api-url"},
	}

	t.Run("no error => update status", func(t *testing.T) {
		oldDynakube := dynakubeBase.DeepCopy()
		fakeClient := fake.NewClientWithIndex(oldDynakube)
		controller := &Controller{
			client:       fakeClient,
			apiReader:    fakeClient,
			requeueAfter: 12345 * time.Second,
		}
		expectedDynakube := dynakubeBase.DeepCopy()
		expectedDynakube.Status = dynakube.DynaKubeStatus{
			Phase: status.Running,
		}

		result, err := controller.handleError(ctx, oldDynakube, nil, oldDynakube.Status)

		require.NoError(t, err)
		assert.Equal(t, controller.requeueAfter, result.RequeueAfter)

		dk := &dynakube.DynaKube{}
		err = fakeClient.Get(ctx, types.NamespacedName{Name: expectedDynakube.Name, Namespace: expectedDynakube.Namespace}, dk)
		require.NoError(t, err)
		assert.Equal(t, expectedDynakube.Status.Phase, dk.Status.Phase)
	})
	t.Run("no error => fail update status => error", func(t *testing.T) {
		oldDynakube := dynakubeBase.DeepCopy()
		fakeClient := fake.NewClientWithIndex()
		controller := &Controller{
			client:    fakeClient,
			apiReader: fakeClient,
		}

		result, err := controller.handleError(ctx, oldDynakube, nil, oldDynakube.Status)
		require.Error(t, err)
		assert.Empty(t, result)
	})
	t.Run("dynatrace server error => no error and fast update interval", func(t *testing.T) {
		oldDynakube := dynakubeBase.DeepCopy()
		fakeClient := fake.NewClientWithIndex()
		controller := &Controller{
			client:    fakeClient,
			apiReader: fakeClient,
		}
		serverError := &core.HTTPError{StatusCode: http.StatusTooManyRequests}

		result, err := controller.handleError(ctx, oldDynakube, serverError, oldDynakube.Status)
		require.NoError(t, err)
		assert.Equal(t, fastRequeueInterval, result.RequeueAfter)
	})
	t.Run("random error => error, set error-phase", func(t *testing.T) {
		oldDynakube := dynakubeBase.DeepCopy()
		fakeClient := fake.NewClientWithIndex(oldDynakube, createCRD(t))
		controller := &Controller{
			client:    fakeClient,
			apiReader: fakeClient,
		}
		randomError := errors.New("BOOM")

		result, err := controller.handleError(ctx, oldDynakube, randomError, oldDynakube.Status)
		assert.Empty(t, result)
		require.Error(t, err)

		dk := &dynakube.DynaKube{}
		err = fakeClient.Get(ctx, types.NamespacedName{Name: oldDynakube.Name, Namespace: oldDynakube.Namespace}, dk)
		require.NoError(t, err)
		assert.Equal(t, status.Error, dk.Status.Phase)
	})
}

func TestSetupTokensAndClient(t *testing.T) {
	ctx := t.Context()

	const (
		tokenValue = "this-is-a-token"
	)

	dkBase := &dynakube.DynaKube{
		Name:      "this-is-a-name",
		Namespace: "dynatrace",
		Spec:      dynakube.DynaKubeSpec{APIURL: "https://test123.dev.dynatracelabs.com/api"},
	}
	tokenSecretBase := &corev1.Secret{
		Name:      dkBase.Tokens(),
		Namespace: dkBase.Namespace,
		Data: map[string][]byte{
			token.APIKey: []byte(tokenValue),
		},
	}

	t.Run("no tokens => error + condition", func(t *testing.T) {
		dk := dkBase.DeepCopy()
		fakeClient := fake.NewClientWithIndex(dk)
		controller := &Controller{
			client:    fakeClient,
			apiReader: fakeClient,
		}

		dtClient, err := controller.setupTokensAndClient(ctx, dk)
		require.Error(t, err)
		assert.Nil(t, dtClient)
		assertTokenCondition(t, dk, true)
	})

	t.Run("dtClient Factory error => error + condition", func(t *testing.T) {
		dk := dkBase.DeepCopy()
		tokenSecret := tokenSecretBase.DeepCopy()
		fakeClient := fake.NewClientWithIndex(dk, tokenSecret)

		controller := &Controller{
			client:          fakeClient,
			apiReader:       fakeClient,
			dtClientFactory: newErrorClientFactory(errors.New("BOOM")),
		}

		dtClient, err := controller.setupTokensAndClient(ctx, dk)
		require.Error(t, err)
		assert.Nil(t, dtClient)
		assertTokenCondition(t, dk, true)
	})
	t.Run("tokens + dtClient ok => no error", func(t *testing.T) {
		// There is also a pull-secret created here, however testing it here is a bit counterintuitive.
		// TODO: Make the pull-secret reconciler mockable, so we can improve this test.
		dk := dkBase.DeepCopy()
		dk.Spec.CustomPullSecret = "custom"
		tokens := &corev1.Secret{
			Name:      dk.Tokens(),
			Namespace: dk.Namespace,
			Data: map[string][]byte{
				token.APIKey: []byte("this is a token"),
			},
		}
		fakeClient := fake.NewClientWithIndex(dk, tokens)

		mockedTokenClient := tokenclientmock.NewClient(t)
		mockedTokenClient.EXPECT().GetScopes(anyCtx, "this is a token").Return([]string{
			tokenclient.ScopeDataExport,
			tokenclient.ScopeSettingsRead,
			tokenclient.ScopeSettingsWrite,
			tokenclient.ScopeInstallerDownload,
			tokenclient.ScopeActiveGateTokenCreate,
		}, nil).Once()

		controller := &Controller{
			client:          fakeClient,
			apiReader:       fakeClient,
			dtClientFactory: newClientFactory(&dynatrace.Client{Token: mockedTokenClient}),
		}

		dtClient, err := controller.setupTokensAndClient(ctx, dk)
		require.NoError(t, err)
		assert.NotNil(t, dtClient)
		assertTokenCondition(t, dk, false)
	})
}

func assertTokenCondition(t *testing.T, dk *dynakube.DynaKube, hasError bool) {
	condition := meta.FindStatusCondition(dk.Status.Conditions, dynakube.TokenConditionType)
	assert.NotNil(t, condition)

	if hasError {
		assert.Equal(t, dynakube.ReasonTokenError, condition.Reason)
		assert.Equal(t, metav1.ConditionFalse, condition.Status)
	} else {
		assert.Equal(t, dynakube.ReasonTokenReady, condition.Reason)
		assert.Equal(t, metav1.ConditionTrue, condition.Status)
	}
}

func TestReconcileComponents(t *testing.T) {
	ctx := t.Context()
	dkBaser := &dynakube.DynaKube{
		Name:      "this-is-a-name",
		Namespace: "dynatrace",
		Spec: dynakube.DynaKubeSpec{
			APIURL:     "this-is-an-api-url",
			OneAgent:   oneagent.Spec{CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{}},
			ActiveGate: activegate.Spec{Capabilities: []activegate.CapabilityDisplayName{activegate.KubeMonCapability.DisplayName}},
		},
	}

	type mockReconciler interface {
		On(methodName string, arguments ...any) *mock.Call
	}

	expectReconcileError := func(t *testing.T, reconciler mockReconciler, reconcileError *error, args ...any) {
		t.Helper()
		uniqueError := fmt.Errorf("BOOM %T", reconciler)
		reconciler.On("Reconcile", append([]any{anyCtx}, args...)...).Return(uniqueError).Once()
		t.Cleanup(func() {
			assert.ErrorIs(t, *reconcileError, uniqueError)
		})
	}

	t.Run("all components reconciled, even in case of errors", func(t *testing.T) {
		dk := dkBaser.DeepCopy()
		fakeClient := fake.NewClientWithIndex(dk)

		mockOneAgentReconciler := newMockOneAgentReconciler(t)
		mockActiveGateReconciler := newMockActiveGateReconciler(t)
		mockKubemonReconciler := newMockKubemonReconciler(t)
		mockInjectionReconciler := newMockInjectionReconciler(t)
		mockLogMonitoringReconciler := newMockLogMonitoringReconciler(t)

		mockExtensionReconciler := newMockExtensionReconciler(t)
		mockKSPMReconciler := newMockKspmReconciler(t)
		mockK8sEntityReconciler := newMockDtSettingReconciler(t)
		mockOTelColReconciler := newMockOTelColReconciler(t)
		mockSelfMonitoringReconciler := newMockOTelColReconciler(t)
		mockIstioReconciler := newMockIstioReconciler(t)

		controller := &Controller{
			client:    fakeClient,
			apiReader: fakeClient,

			logMonitoringReconciler:  mockLogMonitoringReconciler,
			extensionReconciler:      mockExtensionReconciler,
			istioReconciler:          mockIstioReconciler,
			oTelColReconciler:        mockOTelColReconciler,
			selfMonitoringReconciler: mockSelfMonitoringReconciler,
			kspmReconciler:           mockKSPMReconciler,
			k8sEntityReconciler:      mockK8sEntityReconciler,
			oneAgentReconciler:       mockOneAgentReconciler,
			activeGateReconciler:     mockActiveGateReconciler,
			kubemonReconciler:        mockKubemonReconciler,
			injectionReconciler:      mockInjectionReconciler,
		}
		dtClient := &dynatrace.Client{Images: image.NewClient(nil), Settings: settings.NewClient(nil)}

		var err error

		expectReconcileError(t, mockOneAgentReconciler, &err, dk, dtClient, token.Tokens(nil))
		expectReconcileError(t, mockActiveGateReconciler, &err, dk, dtClient, token.Tokens(nil))
		expectReconcileError(t, mockKubemonReconciler, &err, dk, dtClient, token.Tokens(nil))
		expectReconcileError(t, mockInjectionReconciler, &err, dtClient, dk)
		expectReconcileError(t, mockLogMonitoringReconciler, &err, dtClient, dk)
		expectReconcileError(t, mockExtensionReconciler, &err, dtClient.Images, dk)
		expectReconcileError(t, mockOTelColReconciler, &err, dtClient.Images, dk)
		expectReconcileError(t, mockSelfMonitoringReconciler, &err, dtClient.Images, dk)
		expectReconcileError(t, mockKSPMReconciler, &err, dtClient, dk)
		expectReconcileError(t, mockK8sEntityReconciler, &err, dtClient.Settings, dk)

		err = controller.reconcileComponents(ctx, dtClient, dk)
		require.Error(t, err)
	})

	t.Run("exit early in case of no oneagent conncection info", func(t *testing.T) {
		dk := dkBaser.DeepCopy()
		fakeClient := fake.NewClientWithIndex(dk)

		mockActiveGateReconciler := newMockActiveGateReconciler(t)
		mockExtensionReconciler := newMockExtensionReconciler(t)
		mockKubemonReconciler := newMockKubemonReconciler(t)
		mockOTelColReconciler := newMockOTelColReconciler(t)
		mockSelfMonitoringReconciler := newMockOTelColReconciler(t)
		k8sEntityReconciler := newMockDtSettingReconciler(t)
		mockIstioReconciler := newMockIstioReconciler(t)
		mockKSPMReconciler := newMockKspmReconciler(t)

		dtClient := &dynatrace.Client{Images: image.NewClient(nil), Settings: settings.NewClient(nil)}

		mockLogMonitoringReconciler := newMockLogMonitoringReconciler(t)
		mockLogMonitoringReconciler.EXPECT().Reconcile(anyCtx, dtClient, mock.Anything).Return(oaclient.NoCommunicationEndpointsError).Once()

		controller := &Controller{
			client:                   fakeClient,
			apiReader:                fakeClient,
			activeGateReconciler:     mockActiveGateReconciler,
			kubemonReconciler:        mockKubemonReconciler,
			logMonitoringReconciler:  mockLogMonitoringReconciler,
			extensionReconciler:      mockExtensionReconciler,
			oTelColReconciler:        mockOTelColReconciler,
			selfMonitoringReconciler: mockSelfMonitoringReconciler,
			k8sEntityReconciler:      k8sEntityReconciler,
			istioReconciler:          mockIstioReconciler,
			kspmReconciler:           mockKSPMReconciler,
		}

		var err error
		expectReconcileError(t, mockActiveGateReconciler, &err, dk, dtClient, token.Tokens(nil))
		expectReconcileError(t, mockKubemonReconciler, &err, dk, dtClient, token.Tokens(nil))
		expectReconcileError(t, mockExtensionReconciler, &err, dtClient.Images, dk)
		expectReconcileError(t, mockOTelColReconciler, &err, dtClient.Images, dk)
		expectReconcileError(t, mockSelfMonitoringReconciler, &err, dtClient.Images, dk)
		expectReconcileError(t, k8sEntityReconciler, &err, dtClient.Settings, dk)
		expectReconcileError(t, mockKSPMReconciler, &err, dtClient, dk)

		err = controller.reconcileComponents(ctx, dtClient, dk)
		require.Error(t, err)
	})

	t.Run("kubemon rollout in progress does not block other components", func(t *testing.T) {
		dk := dkBaser.DeepCopy()
		fakeClient := fake.NewClientWithIndex(dk)

		mockOneAgentReconciler := newMockOneAgentReconciler(t)
		mockActiveGateReconciler := newMockActiveGateReconciler(t)
		mockKubemonReconciler := newMockKubemonReconciler(t)
		mockInjectionReconciler := newMockInjectionReconciler(t)
		mockLogMonitoringReconciler := newMockLogMonitoringReconciler(t)
		mockExtensionReconciler := newMockExtensionReconciler(t)
		mockKSPMReconciler := newMockKspmReconciler(t)
		mockK8sEntityReconciler := newMockDtSettingReconciler(t)
		mockOTelColReconciler := newMockOTelColReconciler(t)
		mockSelfMonitoringReconciler := newMockOTelColReconciler(t)

		controller := &Controller{
			client:    fakeClient,
			apiReader: fakeClient,

			logMonitoringReconciler:  mockLogMonitoringReconciler,
			extensionReconciler:      mockExtensionReconciler,
			oTelColReconciler:        mockOTelColReconciler,
			selfMonitoringReconciler: mockSelfMonitoringReconciler,
			kspmReconciler:           mockKSPMReconciler,
			k8sEntityReconciler:      mockK8sEntityReconciler,
			oneAgentReconciler:       mockOneAgentReconciler,
			activeGateReconciler:     mockActiveGateReconciler,
			kubemonReconciler:        mockKubemonReconciler,
			injectionReconciler:      mockInjectionReconciler,

			requeueAfter: 10 * time.Minute,
		}
		dtClient := &dynatrace.Client{Images: image.NewClient(nil), Settings: settings.NewClient(nil)}

		mockK8sEntityReconciler.EXPECT().Reconcile(anyCtx, dtClient.Settings, dk).Return(nil).Once()
		mockActiveGateReconciler.EXPECT().Reconcile(anyCtx, dk, dtClient, token.Tokens(nil)).Return(nil).Once()
		mockKubemonReconciler.EXPECT().Reconcile(anyCtx, dk, dtClient, token.Tokens(nil)).Return(k8sstatefulset.ErrRolloutInProgress).Once()
		mockExtensionReconciler.EXPECT().Reconcile(anyCtx, dtClient.Images, dk).Return(nil).Once()
		mockOTelColReconciler.EXPECT().Reconcile(anyCtx, dtClient.Images, dk).Return(nil).Once()
		mockSelfMonitoringReconciler.EXPECT().Reconcile(anyCtx, dtClient.Images, dk).Return(nil).Once()
		mockKSPMReconciler.EXPECT().Reconcile(anyCtx, dtClient, dk).Return(nil).Once()
		mockLogMonitoringReconciler.EXPECT().Reconcile(anyCtx, dtClient, dk).Return(nil).Once()
		mockInjectionReconciler.EXPECT().Reconcile(anyCtx, dtClient, dk).Return(nil).Once()
		mockOneAgentReconciler.EXPECT().Reconcile(anyCtx, dk, dtClient, token.Tokens(nil)).Return(nil).Once()

		err := controller.reconcileComponents(ctx, dtClient, dk)
		require.NoError(t, err)
		assert.Equal(t, fastRequeueInterval, controller.requeueAfter)
	})

	t.Run("kubemon connection info not ready does not block other components", func(t *testing.T) {
		dk := dkBaser.DeepCopy()
		fakeClient := fake.NewClientWithIndex(dk)

		mockOneAgentReconciler := newMockOneAgentReconciler(t)
		mockActiveGateReconciler := newMockActiveGateReconciler(t)
		mockKubemonReconciler := newMockKubemonReconciler(t)
		mockInjectionReconciler := newMockInjectionReconciler(t)
		mockLogMonitoringReconciler := newMockLogMonitoringReconciler(t)
		mockExtensionReconciler := newMockExtensionReconciler(t)
		mockKSPMReconciler := newMockKspmReconciler(t)
		mockK8sEntityReconciler := newMockDtSettingReconciler(t)
		mockOTelColReconciler := newMockOTelColReconciler(t)
		mockSelfMonitoringReconciler := newMockOTelColReconciler(t)

		controller := &Controller{
			client:    fakeClient,
			apiReader: fakeClient,

			logMonitoringReconciler:  mockLogMonitoringReconciler,
			extensionReconciler:      mockExtensionReconciler,
			oTelColReconciler:        mockOTelColReconciler,
			selfMonitoringReconciler: mockSelfMonitoringReconciler,
			kspmReconciler:           mockKSPMReconciler,
			k8sEntityReconciler:      mockK8sEntityReconciler,
			oneAgentReconciler:       mockOneAgentReconciler,
			activeGateReconciler:     mockActiveGateReconciler,
			kubemonReconciler:        mockKubemonReconciler,
			injectionReconciler:      mockInjectionReconciler,

			requeueAfter: 10 * time.Minute,
		}
		dtClient := &dynatrace.Client{Images: image.NewClient(nil), Settings: settings.NewClient(nil)}

		mockK8sEntityReconciler.EXPECT().Reconcile(anyCtx, dtClient.Settings, dk).Return(nil).Once()
		mockActiveGateReconciler.EXPECT().Reconcile(anyCtx, dk, dtClient, token.Tokens(nil)).Return(nil).Once()
		mockKubemonReconciler.EXPECT().Reconcile(anyCtx, dk, dtClient, token.Tokens(nil)).Return(kubemonconnectioninfo.ErrConnectionInfoNotReady).Once()
		mockExtensionReconciler.EXPECT().Reconcile(anyCtx, dtClient.Images, dk).Return(nil).Once()
		mockOTelColReconciler.EXPECT().Reconcile(anyCtx, dtClient.Images, dk).Return(nil).Once()
		mockSelfMonitoringReconciler.EXPECT().Reconcile(anyCtx, dtClient.Images, dk).Return(nil).Once()
		mockKSPMReconciler.EXPECT().Reconcile(anyCtx, dtClient, dk).Return(nil).Once()
		mockLogMonitoringReconciler.EXPECT().Reconcile(anyCtx, dtClient, dk).Return(nil).Once()
		mockInjectionReconciler.EXPECT().Reconcile(anyCtx, dtClient, dk).Return(nil).Once()
		mockOneAgentReconciler.EXPECT().Reconcile(anyCtx, dk, dtClient, token.Tokens(nil)).Return(nil).Once()

		err := controller.reconcileComponents(ctx, dtClient, dk)
		require.NoError(t, err)
		assert.Equal(t, fastRequeueInterval, controller.requeueAfter)
	})
}

func TestReconcileDynaKube(t *testing.T) {
	ctx := t.Context()
	baseDK := &dynakube.DynaKube{
		Name:      testName,
		Namespace: testNamespace,
	}

	fakeClient := fake.NewClient(baseDK, createCRD(t), createAPISecret())

	mockedTokenClient := tokenclientmock.NewClient(t)
	mockedTokenClient.EXPECT().GetScopes(anyCtx, testAPIToken).Return([]string{
		tokenclient.ScopeDataExport,
		tokenclient.ScopeSettingsRead,
		tokenclient.ScopeSettingsWrite,
		tokenclient.ScopeInstallerDownload,
		tokenclient.ScopeActiveGateTokenCreate,
	}, nil)

	dtClient := &dynatrace.Client{
		Images:   image.NewClient(nil),
		Settings: settings.NewClient(nil),
		Token:    mockedTokenClient,
	}

	mockDeploymentMetadataReconciler := newMockDynakubeReconciler(t)
	mockDeploymentMetadataReconciler.EXPECT().Reconcile(anyCtx, anyDynaKube).Return(nil)

	mockProxyReconciler := newMockDynakubeReconciler(t)
	mockProxyReconciler.EXPECT().Reconcile(anyCtx, anyDynaKube).Return(nil)

	mockOneAgentReconciler := newMockOneAgentReconciler(t)
	mockOneAgentReconciler.EXPECT().Reconcile(anyCtx, anyDynaKube, dtClient, mock.Anything).Return(nil)

	mockActiveGateReconciler := newMockActiveGateReconciler(t)
	mockActiveGateReconciler.EXPECT().Reconcile(anyCtx, anyDynaKube, dtClient, mock.Anything).Return(nil)

	mockInjectionReconciler := newMockInjectionReconciler(t)
	mockInjectionReconciler.EXPECT().Reconcile(anyCtx, dtClient, anyDynaKube).Return(nil)

	mockLogMonitoringReconciler := newMockLogMonitoringReconciler(t)
	mockLogMonitoringReconciler.EXPECT().Reconcile(anyCtx, dtClient, anyDynaKube).Return(nil)

	mockExtensionReconciler := newMockExtensionReconciler(t)
	mockExtensionReconciler.EXPECT().Reconcile(anyCtx, dtClient.Images, anyDynaKube).Return(nil)

	mockOTelColReconciler := newMockOTelColReconciler(t)
	mockOTelColReconciler.EXPECT().Reconcile(anyCtx, dtClient.Images, anyDynaKube).Return(nil)

	mockSelfMonitoringReconciler := newMockOTelColReconciler(t)
	mockSelfMonitoringReconciler.EXPECT().Reconcile(anyCtx, dtClient.Images, anyDynaKube).Return(nil)

	mockIstioReconciler := newMockIstioReconciler(t)
	mockIstioReconciler.EXPECT().ReconcileAPIURL(anyCtx, anyDynaKube).Return(nil)

	mockKSPMReconciler := newMockKspmReconciler(t)
	mockKSPMReconciler.EXPECT().Reconcile(anyCtx, dtClient, anyDynaKube).Return(nil)

	mockK8sEntityReconciler := newMockDtSettingReconciler(t)
	mockK8sEntityReconciler.EXPECT().Reconcile(anyCtx, dtClient.Settings, anyDynaKube).Return(nil)

	mockKubemonReconciler := newMockKubemonReconciler(t)
	mockKubemonReconciler.EXPECT().Reconcile(anyCtx, anyDynaKube, mock.Anything, mock.Anything).Return(nil)

	baseController := &Controller{
		apiReader:                    fakeClient,
		client:                       fakeClient,
		deploymentMetadataReconciler: mockDeploymentMetadataReconciler,
		dtClientFactory:              newClientFactory(dtClient),
		extensionReconciler:          mockExtensionReconciler,
		injectionReconciler:          mockInjectionReconciler,
		istioReconciler:              mockIstioReconciler,
		logMonitoringReconciler:      mockLogMonitoringReconciler,
		oTelColReconciler:            mockOTelColReconciler,
		selfMonitoringReconciler:     mockSelfMonitoringReconciler,
		proxyReconciler:              mockProxyReconciler,
		kspmReconciler:               mockKSPMReconciler,
		kubemonReconciler:            mockKubemonReconciler,
		k8sEntityReconciler:          mockK8sEntityReconciler,
		oneAgentReconciler:           mockOneAgentReconciler,
		activeGateReconciler:         mockActiveGateReconciler,
	}

	request := reconcile.Request{
		Name: testName, Namespace: testNamespace,
	}

	t.Run("reconcile the controller and its sub controllers", func(t *testing.T) {
		controller := baseController

		_, err := controller.Reconcile(ctx, request)
		require.NoError(t, err)
	})

	t.Run("reconcile the controller with istio enabled", func(t *testing.T) {
		dk := baseDK.DeepCopy()
		dk.Spec.APIURL = testAPIURL
		dk.Spec.EnableIstio = new(true)

		fakeClient := fake.NewClientWithIndex(dk, createCRD(t), createAPISecret())

		controller := baseController
		controller.client = fakeClient
		controller.apiReader = fakeClient

		_, err := controller.Reconcile(ctx, request)
		require.NoError(t, err)
	})

	t.Run("failing operator root CA reconcile stops before the components", func(t *testing.T) {
		tokenClient := tokenclientmock.NewClient(t)
		tokenClient.EXPECT().GetScopes(anyCtx, testAPIToken).Return([]string{
			tokenclient.ScopeDataExport,
			tokenclient.ScopeSettingsRead,
			tokenclient.ScopeSettingsWrite,
			tokenclient.ScopeInstallerDownload,
			tokenclient.ScopeActiveGateTokenCreate,
		}, nil)

		failingDTClient := &dynatrace.Client{
			Images:   image.NewClient(nil),
			Settings: settings.NewClient(nil),
			Token:    tokenClient,
		}

		metadataReconciler := newMockDynakubeReconciler(t)
		metadataReconciler.EXPECT().Reconcile(anyCtx, anyDynaKube).Return(nil)

		proxyReconciler := newMockDynakubeReconciler(t)
		proxyReconciler.EXPECT().Reconcile(anyCtx, anyDynaKube).Return(nil)

		istioReconciler := newMockIstioReconciler(t)
		istioReconciler.EXPECT().ReconcileAPIURL(anyCtx, anyDynaKube).Return(nil)

		// component reconcilers are intentionally left nil, calling any of them would panic
		controller := &Controller{
			apiReader:                    fakeClient,
			client:                       caErrorClient{Client: fakeClient},
			deploymentMetadataReconciler: metadataReconciler,
			dtClientFactory:              newClientFactory(failingDTClient),
			istioReconciler:              istioReconciler,
			proxyReconciler:              proxyReconciler,
		}

		_, err := controller.Reconcile(ctx, request)
		require.Error(t, err)
	})

	t.Run("reconciling the controller with istio enabled (but without valid API URL) should fail", func(t *testing.T) {
		dk := baseDK.DeepCopy()
		dk.Spec.EnableIstio = new(true)

		fakeClient := fake.NewClientWithIndex(dk, createAPISecret())

		controller := baseController
		controller.client = fakeClient
		controller.apiReader = fakeClient

		_, err := controller.Reconcile(ctx, request)
		require.Error(t, err)
	})
}

// caErrorClient fails reading the operator root CA Secret, everything else works
type caErrorClient struct {
	client.Client
}

func (clt caErrorClient) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if key.Name == tls.CASecretName {
		return errors.New("tls ca failure")
	}

	return clt.Client.Get(ctx, key, obj, opts...)
}

func TestMapCAChange(t *testing.T) {
	t.Run("all DynaKubes are reconciled", func(t *testing.T) {
		controller := &Controller{client: fake.NewClient(
			&dynakube.DynaKube{Name: "one", Namespace: testNamespace},
			&dynakube.DynaKube{Name: "two", Namespace: testNamespace},
		)}

		requests := controller.mapCAChange(t.Context(), nil)

		assert.ElementsMatch(t, []reconcile.Request{
			{Name: "one", Namespace: testNamespace},
			{Name: "two", Namespace: testNamespace},
		}, requests)
	})

	t.Run("no DynaKubes, no requests", func(t *testing.T) {
		controller := &Controller{client: fake.NewClient()}

		assert.Empty(t, controller.mapCAChange(t.Context(), nil))
	})

	t.Run("list error, no requests", func(t *testing.T) {
		controller := &Controller{client: errorClient{Client: fake.NewClient()}}

		assert.Empty(t, controller.mapCAChange(t.Context(), nil))
	})
}

type errorClient struct {
	client.Client
}

func (clt errorClient) Get(_ context.Context, _ client.ObjectKey, _ client.Object, _ ...client.GetOption) error {
	return errors.New("fake error")
}

func (clt errorClient) List(context.Context, client.ObjectList, ...client.ListOption) error {
	return errors.New("fake error")
}

func TestGetDynakube(t *testing.T) {
	t.Run("get dynakube", func(t *testing.T) {
		fakeClient := fake.NewClient(&dynakube.DynaKube{
			Name:      testName,
			Namespace: testNamespace,
			Spec: dynakube.DynaKubeSpec{
				OneAgent: oneagent.Spec{
					CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
				},
			},
		})
		controller := &Controller{
			client:    fakeClient,
			apiReader: fakeClient,
		}
		ctx := t.Context()
		dynakube, err := controller.getDynakubeOrCleanup(ctx, testName, testNamespace)

		assert.NotNil(t, dynakube)
		require.NoError(t, err)

		assert.Equal(t, testName, dynakube.Name)
		assert.Equal(t, testNamespace, dynakube.Namespace)
		assert.NotNil(t, dynakube.Spec.OneAgent.CloudNativeFullStack)
	})
	t.Run("unmap if not not found", func(t *testing.T) {
		namespace := &corev1.Namespace{
			Name:   testNamespace,
			Labels: map[string]string{dtwebhook.InjectionInstanceLabel: testName},
		}
		fakeClient := fake.NewClient(namespace)
		controller := &Controller{
			client:    fakeClient,
			apiReader: fakeClient,
		}
		ctx := t.Context()
		dynakube, err := controller.getDynakubeOrCleanup(ctx, testName, testNamespace)

		assert.Nil(t, dynakube)
		require.NoError(t, err)

		err = fakeClient.Get(ctx, client.ObjectKey{Name: testNamespace}, namespace)
		require.NoError(t, err)
		assert.NotContains(t, namespace.Labels, dtwebhook.InjectionInstanceLabel)
	})
	t.Run("return unknown error", func(t *testing.T) {
		controller := &Controller{
			client:    errorClient{},
			apiReader: errorClient{},
		}

		ctx := t.Context()
		dk, err := controller.getDynakubeOrCleanup(ctx, testName, testNamespace)

		assert.Nil(t, dk)
		require.EqualError(t, err, "fake error")
	})
}

func TestTokenIDsInStatus(t *testing.T) {
	ctx := t.Context()
	private := strings.Repeat("P", 64)
	apiToken := "dt0c01.APITOKEN." + private
	dataIngestToken := "dt0c01.INGESTTK." + private

	newController := func(t *testing.T, objs ...client.Object) *Controller {
		fakeClient := fake.NewClient(objs...)

		mockedTokenClient := tokenclientmock.NewClient(t)
		mockedTokenClient.EXPECT().GetScopes(anyCtx, mock.Anything).Return([]string{}, nil).Maybe()

		return &Controller{
			client:          fakeClient,
			apiReader:       fakeClient,
			dtClientFactory: newClientFactory(&dynatrace.Client{Token: mockedTokenClient}),
		}
	}

	t.Run("IDs are replaced on token rotation even if scope verification fails", func(t *testing.T) {
		dk := &dynakube.DynaKube{Name: testName, Namespace: testNamespace}
		dk.Status.APIToken.PublicID = "dt0c01.OUTDATED"
		dk.Status.DataIngestToken.PublicID = "dt0c01.OUTDATED"
		controller := newController(t, &corev1.Secret{
			Name:      testName,
			Namespace: testNamespace,
			Data: map[string][]byte{
				token.APIKey:        []byte(apiToken),
				token.DataIngestKey: []byte(dataIngestToken),
			},
		})

		_, err := controller.setupTokensAndClient(ctx, dk)

		require.Error(t, err) // required scopes are missing
		assert.Equal(t, "dt0c01.APITOKEN", dk.Status.APIToken.PublicID)
		assert.Equal(t, "dt0c01.INGESTTK", dk.Status.DataIngestToken.PublicID)
		require.NotNil(t, dk.Status.DataIngestToken.Platform)
		assert.False(t, *dk.Status.DataIngestToken.Platform)
	})

	t.Run("data ingest token ID is cleared if it is removed from the secret", func(t *testing.T) {
		dk := &dynakube.DynaKube{Name: testName, Namespace: testNamespace}
		dk.Status.DataIngestToken.PublicID = "dt0c01.OUTDATED"
		controller := newController(t, &corev1.Secret{
			Name:      testName,
			Namespace: testNamespace,
			Data:      map[string][]byte{token.APIKey: []byte(apiToken)},
		})

		_, _ = controller.setupTokensAndClient(ctx, dk)

		assert.Equal(t, "dt0c01.APITOKEN", dk.Status.APIToken.PublicID)
		assert.Empty(t, dk.Status.DataIngestToken.PublicID)
	})

	t.Run("status is kept if the token secret can't be read", func(t *testing.T) {
		dk := &dynakube.DynaKube{Name: testName, Namespace: testNamespace}
		dk.Status.APIToken.PublicID = "dt0c01.PREVIOUS"
		dk.Status.APIToken.Platform = new(true)
		dk.Status.DataIngestToken.PublicID = "dt0c01.PREVIOUS"
		dk.Status.DataIngestToken.Platform = new(true)

		_, err := newController(t).setupTokensAndClient(ctx, dk)

		require.Error(t, err)
		assert.Equal(t, "dt0c01.PREVIOUS", dk.Status.APIToken.PublicID)
		assert.Equal(t, "dt0c01.PREVIOUS", dk.Status.DataIngestToken.PublicID)
		assert.True(t, dk.HasPlatformToken())
		require.NotNil(t, dk.Status.DataIngestToken.Platform)
		assert.True(t, *dk.Status.DataIngestToken.Platform)
	})

	t.Run("status is kept if the api token is missing from the secret", func(t *testing.T) {
		dk := &dynakube.DynaKube{Name: testName, Namespace: testNamespace}
		dk.Status.APIToken.PublicID = "dt0c01.PREVIOUS"
		dk.Status.APIToken.Platform = new(true)
		dk.Status.DataIngestToken.PublicID = "dt0c01.PREVIOUS"
		controller := newController(t, &corev1.Secret{
			Name:      testName,
			Namespace: testNamespace,
			Data:      map[string][]byte{token.DataIngestKey: []byte(dataIngestToken)},
		})

		_, err := controller.setupTokensAndClient(ctx, dk)

		require.Error(t, err)
		assert.Equal(t, "dt0c01.PREVIOUS", dk.Status.APIToken.PublicID)
		assert.Equal(t, "dt0c01.PREVIOUS", dk.Status.DataIngestToken.PublicID)
		assert.True(t, dk.HasPlatformToken())
	})

	t.Run("ID is cleared if the token has surrounding whitespace", func(t *testing.T) {
		dk := &dynakube.DynaKube{Name: testName, Namespace: testNamespace}
		dk.Status.APIToken.PublicID = "dt0c01.OUTDATED"
		controller := newController(t, &corev1.Secret{
			Name:      testName,
			Namespace: testNamespace,
			Data:      map[string][]byte{token.APIKey: []byte(apiToken + "\n")},
		})

		_, err := controller.setupTokensAndClient(ctx, dk)

		require.Error(t, err)
		assert.Empty(t, dk.Status.APIToken.PublicID)
	})

	t.Run("ID is cleared if the token is malformed", func(t *testing.T) {
		dk := &dynakube.DynaKube{Name: testName, Namespace: testNamespace}
		dk.Status.APIToken.PublicID = "dt0c01.OUTDATED"
		controller := newController(t, &corev1.Secret{
			Name:      testName,
			Namespace: testNamespace,
			Data:      map[string][]byte{token.APIKey: []byte("malformed-secret")},
		})

		_, err := controller.setupTokensAndClient(ctx, dk)

		require.Error(t, err)

		assert.Empty(t, dk.Status.APIToken.PublicID)
	})
}

func TestTokenConditions(t *testing.T) {
	ctx := t.Context()

	t.Run("token condition error is set if token secret is missing", func(t *testing.T) {
		fakeClient := fake.NewClient()
		dk := &dynakube.DynaKube{}
		controller := &Controller{
			client:    fakeClient,
			apiReader: fakeClient,
		}

		_, err := controller.setupTokensAndClient(ctx, dk)

		require.Error(t, err)
		assertCondition(t, dk, dynakube.TokenConditionType, metav1.ConditionFalse, dynakube.ReasonTokenError, TokenVerificationFailedConditionMessage)
	})
	t.Run("token condition error is set if token verification fails", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name:      testName,
			Namespace: testNamespace,
		}
		fakeClient := fake.NewClient(&corev1.Secret{
			Name:      testName,
			Namespace: testNamespace,
			Data: map[string][]byte{
				token.APIKey: []byte(testAPIToken),
			},
		})

		mockedTokenClient := tokenclientmock.NewClient(t)
		mockedTokenClient.EXPECT().GetScopes(anyCtx, testAPIToken).Return(nil, &core.HTTPError{
			Message:    "test-error",
			StatusCode: 1234,
		})

		controller := &Controller{
			client:          fakeClient,
			apiReader:       fakeClient,
			dtClientFactory: newClientFactory(&dynatrace.Client{Token: mockedTokenClient}),
		}

		_, err := controller.setupTokensAndClient(ctx, dk)

		require.Error(t, err)
		assertCondition(t, dk, dynakube.TokenConditionType, metav1.ConditionFalse, dynakube.ReasonTokenError, TokenVerificationFailedConditionMessage)
	})
	t.Run("invalid trustedCAs is reported as TrustedCAsError with its real cause", func(t *testing.T) {
		const caConfigMapName = "test-trusted-cas"

		tests := []struct {
			name            string
			objects         []client.Object
			expectedMessage string
		}{
			{
				name:            "configmap is missing",
				expectedMessage: `invalid trustedCAs: configmaps "test-trusted-cas" not found`,
			},
			{
				name: "configmap has no certs key",
				objects: []client.Object{
					&corev1.ConfigMap{
						Name:      caConfigMapName,
						Namespace: testNamespace,
						Data:      map[string]string{"unrelated": "value"},
					},
				},
				expectedMessage: `invalid trustedCAs: no PEM encoded certificate found in key "certs" of configmap "test-trusted-cas"`,
			},
			{
				name: "configmap has an empty certs key",
				objects: []client.Object{
					&corev1.ConfigMap{
						Name:      caConfigMapName,
						Namespace: testNamespace,
						Data:      map[string]string{dynakube.TrustedCAKey: ""},
					},
				},
				expectedMessage: `invalid trustedCAs: no PEM encoded certificate found in key "certs" of configmap "test-trusted-cas"`,
			},
			{
				name: "certs key does not contain a PEM certificate",
				objects: []client.Object{
					&corev1.ConfigMap{
						Name:      caConfigMapName,
						Namespace: testNamespace,
						Data:      map[string]string{dynakube.TrustedCAKey: "this is not a certificate"},
					},
				},
				expectedMessage: `invalid trustedCAs: no PEM encoded certificate found in key "certs" of configmap "test-trusted-cas"`,
			},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				dk := &dynakube.DynaKube{
					Name:      testName,
					Namespace: testNamespace,
					Spec:      dynakube.DynaKubeSpec{APIURL: "https://test.endpoint.com/api", TrustedCAs: caConfigMapName},
				}
				tokenSecret := &corev1.Secret{
					Name:      testName,
					Namespace: testNamespace,
					Data:      map[string][]byte{token.APIKey: []byte(testAPIToken)},
				}
				fakeClient := fake.NewClient(append([]client.Object{dk, tokenSecret}, test.objects...)...)

				// real factory on purpose, the error has to come from the real trustedCAs handling
				controller := &Controller{
					client:          fakeClient,
					apiReader:       fakeClient,
					dtClientFactory: dynatrace.NewClientFromDynakube,
				}

				dtClient, err := controller.setupTokensAndClient(ctx, dk)

				require.ErrorIs(t, err, dynatrace.ErrInvalidTrustedCAs)
				assert.Nil(t, dtClient)
				assertCondition(t, dk, dynakube.TokenConditionType, metav1.ConditionFalse, ReasonTrustedCAsError, test.expectedMessage)
			})
		}
	})
	t.Run("trustedCAs configmap read error is reported as TrustedCAsError without the raw error", func(t *testing.T) {
		const caConfigMapName = "test-trusted-cas"

		dk := &dynakube.DynaKube{
			Name:      testName,
			Namespace: testNamespace,
			Spec:      dynakube.DynaKubeSpec{APIURL: "https://test.endpoint.com/api", TrustedCAs: caConfigMapName},
		}
		tokenSecret := &corev1.Secret{
			Name:      testName,
			Namespace: testNamespace,
			Data:      map[string][]byte{token.APIKey: []byte(testAPIToken)},
		}
		// only the configmap read fails, the token secret is read normally
		fakeClient := fake.NewClientWithInterceptors(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, ok := obj.(*corev1.ConfigMap); ok {
					return errors.New(`configmaps "test-trusted-cas" is forbidden`)
				}

				return c.Get(ctx, key, obj, opts...)
			},
		}, dk, tokenSecret)

		controller := &Controller{
			client:          fakeClient,
			apiReader:       fakeClient,
			dtClientFactory: dynatrace.NewClientFromDynakube,
		}

		_, err := controller.setupTokensAndClient(ctx, dk)

		require.ErrorIs(t, err, dynatrace.ErrGetTrustedCAs)
		assertCondition(t, dk, dynakube.TokenConditionType, metav1.ConditionFalse, ReasonTrustedCAsError,
			"failed to get trustedCAs configmap")
	})
	t.Run("invalid proxy secret is reported as ProxyError with its real cause", func(t *testing.T) {
		const proxySecretName = "test-proxy"

		tests := []struct {
			name            string
			objects         []client.Object
			expectedMessage string
		}{
			{
				name:            "secret is missing",
				expectedMessage: `invalid proxy: failed to get proxy from test-proxy secret: secrets "test-proxy" not found`,
			},
			{
				name: "secret has no proxy key",
				objects: []client.Object{
					&corev1.Secret{
						Name:      proxySecretName,
						Namespace: testNamespace,
						Data:      map[string][]byte{"unrelated": []byte("value")},
					},
				},
				expectedMessage: `invalid proxy: missing proxy key "proxy" in secret "test-proxy"`,
			},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				dk := &dynakube.DynaKube{
					Name:      testName,
					Namespace: testNamespace,
					Spec: dynakube.DynaKubeSpec{
						APIURL: "https://test.endpoint.com/api",
						Proxy:  &apitypes.ValueSource{ValueFrom: proxySecretName},
					},
				}
				tokenSecret := &corev1.Secret{
					Name:      testName,
					Namespace: testNamespace,
					Data:      map[string][]byte{token.APIKey: []byte(testAPIToken)},
				}
				fakeClient := fake.NewClient(append([]client.Object{dk, tokenSecret}, test.objects...)...)

				// real factory on purpose, the error has to come from the real proxy handling
				controller := &Controller{
					client:          fakeClient,
					apiReader:       fakeClient,
					dtClientFactory: dynatrace.NewClientFromDynakube,
				}

				dtClient, err := controller.setupTokensAndClient(ctx, dk)

				require.ErrorIs(t, err, dynatrace.ErrInvalidProxy)
				assert.Nil(t, dtClient)
				assertCondition(t, dk, dynakube.TokenConditionType, metav1.ConditionFalse, ReasonProxyError, test.expectedMessage)
			})
		}
	})
	t.Run("proxy secret read error is reported as ProxyError without the raw error", func(t *testing.T) {
		const proxySecretName = "test-proxy"

		dk := &dynakube.DynaKube{
			Name:      testName,
			Namespace: testNamespace,
			Spec: dynakube.DynaKubeSpec{
				APIURL: "https://test.endpoint.com/api",
				Proxy:  &apitypes.ValueSource{ValueFrom: proxySecretName},
			},
		}
		tokenSecret := &corev1.Secret{
			Name:      testName,
			Namespace: testNamespace,
			Data:      map[string][]byte{token.APIKey: []byte(testAPIToken)},
		}
		// only the proxy secret read fails, the token secret is read normally
		fakeClient := fake.NewClientWithInterceptors(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if key.Name == proxySecretName {
					return errors.New(`secrets "test-proxy" is forbidden`)
				}

				return c.Get(ctx, key, obj, opts...)
			},
		}, dk, tokenSecret)

		controller := &Controller{
			client:          fakeClient,
			apiReader:       fakeClient,
			dtClientFactory: dynatrace.NewClientFromDynakube,
		}

		_, err := controller.setupTokensAndClient(ctx, dk)

		require.ErrorIs(t, err, dynatrace.ErrGetProxy)
		assertCondition(t, dk, dynakube.TokenConditionType, metav1.ConditionFalse, ReasonProxyError,
			"failed to get proxy secret")
	})
	t.Run("token condition recovers once the proxy secret is fixed", func(t *testing.T) {
		const proxySecretName = "test-proxy"

		dk := &dynakube.DynaKube{
			Name:      testName,
			Namespace: testNamespace,
			Spec: dynakube.DynaKubeSpec{
				APIURL: "https://test.endpoint.com/api",
				Proxy:  &apitypes.ValueSource{ValueFrom: proxySecretName},
			},
		}
		tokenSecret := &corev1.Secret{
			Name:      testName,
			Namespace: testNamespace,
			Data:      map[string][]byte{token.APIKey: []byte(testAPIToken)},
		}
		fakeClient := fake.NewClient(dk, tokenSecret)

		mockedTokenClient := tokenclientmock.NewClient(t)
		mockedTokenClient.EXPECT().GetScopes(anyCtx, testAPIToken).Return([]string{
			tokenclient.ScopeDataExport,
			tokenclient.ScopeSettingsRead,
			tokenclient.ScopeSettingsWrite,
			tokenclient.ScopeInstallerDownload,
			tokenclient.ScopeActiveGateTokenCreate,
		}, nil).Once()

		controller := &Controller{
			client:          fakeClient,
			apiReader:       fakeClient,
			dtClientFactory: newValidatingClientFactory(&dynatrace.Client{Token: mockedTokenClient}),
		}

		_, err := controller.setupTokensAndClient(ctx, dk)
		require.ErrorIs(t, err, dynatrace.ErrInvalidProxy)
		assertCondition(t, dk, dynakube.TokenConditionType, metav1.ConditionFalse, ReasonProxyError,
			`invalid proxy: failed to get proxy from test-proxy secret: secrets "test-proxy" not found`)

		require.NoError(t, fakeClient.Create(ctx, &corev1.Secret{
			Name:      proxySecretName,
			Namespace: testNamespace,
			Data:      map[string][]byte{dynakube.ProxyKey: []byte("http://proxy.example.com:3128")},
		}))

		dtClient, err := controller.setupTokensAndClient(ctx, dk)
		require.NoError(t, err)
		assert.NotNil(t, dtClient)
		assertCondition(t, dk, dynakube.TokenConditionType, metav1.ConditionTrue, dynakube.ReasonTokenReady, TokenWithoutDataIngestConditionMessage)
	})
	t.Run("token condition recovers once the trustedCAs configmap is fixed", func(t *testing.T) {
		const caConfigMapName = "test-trusted-cas"

		ca, err := certificates.NewCA(time.Now())
		require.NoError(t, err)

		dk := &dynakube.DynaKube{
			Name:      testName,
			Namespace: testNamespace,
			Spec: dynakube.DynaKubeSpec{
				APIURL:     "https://test.endpoint.com/api",
				TrustedCAs: caConfigMapName,
			},
		}
		tokenSecret := &corev1.Secret{
			Name:      testName,
			Namespace: testNamespace,
			Data:      map[string][]byte{token.APIKey: []byte(testAPIToken)},
		}
		fakeClient := fake.NewClient(dk, tokenSecret)

		mockedTokenClient := tokenclientmock.NewClient(t)
		mockedTokenClient.EXPECT().GetScopes(anyCtx, testAPIToken).Return([]string{
			tokenclient.ScopeDataExport,
			tokenclient.ScopeSettingsRead,
			tokenclient.ScopeSettingsWrite,
			tokenclient.ScopeInstallerDownload,
			tokenclient.ScopeActiveGateTokenCreate,
		}, nil).Once()

		controller := &Controller{
			client:          fakeClient,
			apiReader:       fakeClient,
			dtClientFactory: newValidatingClientFactory(&dynatrace.Client{Token: mockedTokenClient}),
		}

		_, err = controller.setupTokensAndClient(ctx, dk)
		require.ErrorIs(t, err, dynatrace.ErrInvalidTrustedCAs)
		assertCondition(t, dk, dynakube.TokenConditionType, metav1.ConditionFalse, ReasonTrustedCAsError,
			`invalid trustedCAs: configmaps "test-trusted-cas" not found`)

		require.NoError(t, fakeClient.Create(ctx, &corev1.ConfigMap{
			Name:      caConfigMapName,
			Namespace: testNamespace,
			Data:      map[string]string{dynakube.TrustedCAKey: string(ca.CertPEM)},
		}))

		dtClient, err := controller.setupTokensAndClient(ctx, dk)
		require.NoError(t, err)
		assert.NotNil(t, dtClient)
		assertCondition(t, dk, dynakube.TokenConditionType, metav1.ConditionTrue, dynakube.ReasonTokenReady, TokenWithoutDataIngestConditionMessage)
	})
	t.Run("token condition is set if required scopes are missing", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name:      testName,
			Namespace: testNamespace,
		}
		fakeClient := fake.NewClient(&corev1.Secret{
			Name:      testName,
			Namespace: testNamespace,
			Data: map[string][]byte{
				token.APIKey: []byte(testAPIToken),
			},
		})

		mockedTokenClient := tokenclientmock.NewClient(t)
		mockedTokenClient.EXPECT().GetScopes(anyCtx, testAPIToken).Return([]string{}, nil)

		dtClientFactory := newClientFactory(&dynatrace.Client{Token: mockedTokenClient})

		controller := &Controller{
			client:          fakeClient,
			apiReader:       fakeClient,
			dtClientFactory: dtClientFactory,
		}

		_, err := controller.setupTokensAndClient(ctx, dk)

		require.Error(t, err)
		assertCondition(t, dk, dynakube.TokenConditionType, metav1.ConditionFalse, dynakube.ReasonTokenError, fmt.Sprintf(TokenScopesMissingConditionMessage, "DataExport, InstallerDownload"))
	})
	t.Run("token status condition remains unchanged unless new condition doesn't match", func(t *testing.T) {
		transitionTime := metav1.NewTime(time.Now())
		dk := &dynakube.DynaKube{
			Name:      testName,
			Namespace: testNamespace,
			Status: dynakube.DynaKubeStatus{
				Conditions: []metav1.Condition{
					{
						Type:               dynakube.TokenConditionType,
						Status:             metav1.ConditionTrue,
						LastTransitionTime: transitionTime,
						Reason:             dynakube.ReasonTokenReady,
						Message:            testMessage,
					},
				},
			},
		}

		newCondition := metav1.Condition{
			Type:               dynakube.TokenConditionType,
			Status:             metav1.ConditionTrue,
			LastTransitionTime: transitionTime,
			Reason:             dynakube.ReasonTokenReady,
			Message:            testMessage,
		}

		controller := &Controller{}
		controller.setCondition(dk, newCondition)

		assertCondition(t, dk, newCondition.Type, newCondition.Status, newCondition.Reason, newCondition.Message)
	})
	t.Run("deprecated conditions types are removed", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name:      testName,
			Namespace: testNamespace,
			Status: dynakube.DynaKubeStatus{
				Conditions: []metav1.Condition{
					{
						Type: dynakube.APITokenConditionType,
					},
					{
						Type: dynakube.DataIngestTokenConditionType,
					},
				},
			},
		}

		controller := &Controller{}
		controller.removeDeprecatedConditionTypes(dk)
		assert.Empty(t, dk.Status.Conditions)
	})
}

func assertCondition(t *testing.T, dk *dynakube.DynaKube, expectedConditionType string, expectedConditionStatus metav1.ConditionStatus, expectedReason string, expectedMessage string) { //nolint:revive // argument-limit
	t.Helper()

	actualCondition := meta.FindStatusCondition(dk.Status.Conditions, expectedConditionType)
	require.NotNil(t, actualCondition)
	assert.Equal(t, expectedConditionStatus, actualCondition.Status)
	assert.Equal(t, expectedReason, actualCondition.Reason)
	assert.Equal(t, expectedMessage, actualCondition.Message)
}

func TestTokenConditionsOptionalScopes(t *testing.T) {
	t.Run("conditions not set", func(t *testing.T) {
		dk := createDynakubeWithK8SMonitoring()

		fakeClient := fake.NewClient()

		controller := &Controller{
			client:    fakeClient,
			apiReader: fakeClient,
		}

		_, err := controller.setupTokensAndClient(t.Context(), dk)
		require.Error(t, err)

		assertCondition(t, dk, dynakube.TokenConditionType, metav1.ConditionFalse, dynakube.ReasonTokenError, TokenVerificationFailedConditionMessage)
		assert.Nil(t, dk.Status.APIToken.AvailableOptionalScopes.SettingsRead)
		assert.Nil(t, dk.Status.APIToken.AvailableOptionalScopes.SettingsWrite)
	})
	t.Run("no missing scopes", func(t *testing.T) {
		dk := createDynakubeWithK8SMonitoring()

		controller := createFakeControllerAndClients(t, []string{
			tokenclient.ScopeDataExport,
			tokenclient.ScopeSettingsRead,
			tokenclient.ScopeSettingsWrite,
			tokenclient.ScopeInstallerDownload,
			tokenclient.ScopeActiveGateTokenCreate,
		})

		_, err := controller.setupTokensAndClient(t.Context(), dk)
		require.NoError(t, err)

		require.NotNil(t, dk.Status.APIToken.AvailableOptionalScopes.SettingsRead)
		assert.True(t, *dk.Status.APIToken.AvailableOptionalScopes.SettingsRead)
		require.NotNil(t, dk.Status.APIToken.AvailableOptionalScopes.SettingsWrite)
		assert.True(t, *dk.Status.APIToken.AvailableOptionalScopes.SettingsWrite)
		assert.False(t, ptr.Deref(dk.Status.APIToken.Platform, false))
	})
	t.Run("one optional scopes missing", func(t *testing.T) {
		dk := createDynakubeWithK8SMonitoring()

		controller := createFakeControllerAndClients(t, []string{
			tokenclient.ScopeDataExport,
			tokenclient.ScopeSettingsRead,
			tokenclient.ScopeSettingsWrite,
			tokenclient.ScopeInstallerDownload,
			tokenclient.ScopeActiveGateTokenCreate,
		})

		_, err := controller.setupTokensAndClient(t.Context(), dk)
		require.NoError(t, err)

		require.NotNil(t, dk.Status.APIToken.AvailableOptionalScopes.SettingsRead)
		assert.True(t, *dk.Status.APIToken.AvailableOptionalScopes.SettingsRead)
		require.NotNil(t, dk.Status.APIToken.AvailableOptionalScopes.SettingsWrite)
		assert.True(t, *dk.Status.APIToken.AvailableOptionalScopes.SettingsWrite)
		assert.False(t, ptr.Deref(dk.Status.APIToken.Platform, false))
	})
	t.Run("all optional scopes missing", func(t *testing.T) {
		dk := createDynakubeWithK8SMonitoring()

		controller := createFakeControllerAndClients(t, []string{
			tokenclient.ScopeDataExport,
			tokenclient.ScopeInstallerDownload,
			tokenclient.ScopeActiveGateTokenCreate,
		})

		_, err := controller.setupTokensAndClient(t.Context(), dk)
		require.NoError(t, err)

		require.NotNil(t, dk.Status.APIToken.AvailableOptionalScopes.SettingsRead)
		assert.False(t, *dk.Status.APIToken.AvailableOptionalScopes.SettingsRead)
		require.NotNil(t, dk.Status.APIToken.AvailableOptionalScopes.SettingsWrite)
		assert.False(t, *dk.Status.APIToken.AvailableOptionalScopes.SettingsWrite)
		assert.False(t, ptr.Deref(dk.Status.APIToken.Platform, false))
	})
	t.Run("state of the optional scopes condition", func(t *testing.T) {
		dk := createDynakubeWithK8SMonitoring()
		tokenScopesWithoutSettingsWrite := []string{
			tokenclient.ScopeDataExport,
			tokenclient.ScopeSettingsRead,
			tokenclient.ScopeInstallerDownload,
			tokenclient.ScopeActiveGateTokenCreate,
		}
		tokenScopes := []string{
			tokenclient.ScopeDataExport,
			tokenclient.ScopeSettingsRead,
			tokenclient.ScopeSettingsWrite,
			tokenclient.ScopeInstallerDownload,
			tokenclient.ScopeActiveGateTokenCreate,
		}

		testCases := []struct {
			description          string
			firstCallReturns     []string
			secondCallReturns    []string
			firstCallCondExists  bool
			secondCallCondExists bool
		}{
			{
				description:          "condition not exists",
				firstCallReturns:     tokenScopes,
				secondCallReturns:    tokenScopes,
				firstCallCondExists:  false,
				secondCallCondExists: false,
			},
			{
				description:          "condition exists",
				firstCallReturns:     tokenScopesWithoutSettingsWrite,
				secondCallReturns:    tokenScopesWithoutSettingsWrite,
				firstCallCondExists:  true,
				secondCallCondExists: true,
			},
			{
				description:          "condition set",
				firstCallReturns:     tokenScopes,
				secondCallReturns:    tokenScopesWithoutSettingsWrite,
				firstCallCondExists:  false,
				secondCallCondExists: true,
			},
			{
				description:          "condition deleted",
				firstCallReturns:     tokenScopesWithoutSettingsWrite,
				secondCallReturns:    tokenScopes,
				firstCallCondExists:  true,
				secondCallCondExists: false,
			},
		}

		for _, testCase := range testCases {
			fakeClient := fake.NewClient(createAPISecret())

			mockedTokenClient := tokenclientmock.NewClient(t)
			mockedTokenClient.EXPECT().GetScopes(anyCtx, testAPIToken).Return(testCase.firstCallReturns, nil).Once()
			mockedTokenClient.EXPECT().GetScopes(anyCtx, testAPIToken).Return(testCase.secondCallReturns, nil).Once()

			controller := &Controller{
				client:          fakeClient,
				apiReader:       fakeClient,
				dtClientFactory: newClientFactory(&dynatrace.Client{Token: mockedTokenClient}),
			}

			_, err := controller.setupTokensAndClient(t.Context(), dk)
			require.NoError(t, err, testCase.description)

			condition := meta.FindStatusCondition(*dk.Conditions(), conditionTypeAPITokenOptionalScopes)
			if testCase.firstCallCondExists {
				assert.NotNil(t, condition, testCase.description)
			} else {
				assert.Nil(t, condition, testCase.description)
			}

			_, err = controller.setupTokensAndClient(t.Context(), dk)
			require.NoError(t, err)

			condition = meta.FindStatusCondition(*dk.Conditions(), conditionTypeAPITokenOptionalScopes)
			if testCase.secondCallCondExists {
				assert.NotNil(t, condition, testCase.description)
			} else {
				assert.Nil(t, condition, testCase.description)
			}

			assert.False(t, ptr.Deref(dk.Status.APIToken.Platform, false))
		}
	})

	t.Run("migrate away from platform token", func(t *testing.T) {
		dk := createDynakubeWithK8SMonitoring()
		dk.Status.APIToken.Platform = new(true)

		controller := createFakeControllerAndClients(t, []string{
			tokenclient.ScopeDataExport,
			tokenclient.ScopeInstallerDownload,
			tokenclient.ScopeActiveGateTokenCreate,
		})

		_, err := controller.setupTokensAndClient(t.Context(), dk)
		require.NoError(t, err)

		require.NotNil(t, dk.Status.APIToken.AvailableOptionalScopes.SettingsRead)
		assert.False(t, *dk.Status.APIToken.AvailableOptionalScopes.SettingsRead)
		require.NotNil(t, dk.Status.APIToken.AvailableOptionalScopes.SettingsWrite)
		assert.False(t, *dk.Status.APIToken.AvailableOptionalScopes.SettingsWrite)
		assert.False(t, ptr.Deref(dk.Status.APIToken.Platform, false))
	})
}

func TestTokenConditionsOptionalScopesWithRegistrationDisabled(t *testing.T) {
	const kubeSystemUUID = "kube-system-uuid"

	requiredScopes := []string{
		tokenclient.ScopeDataExport,
		tokenclient.ScopeInstallerDownload,
		tokenclient.ScopeActiveGateTokenCreate,
	}
	allScopes := []string{
		tokenclient.ScopeDataExport,
		tokenclient.ScopeInstallerDownload,
		tokenclient.ScopeActiveGateTokenCreate,
		tokenclient.ScopeSettingsRead,
		tokenclient.ScopeSettingsWrite,
	}

	t.Run("kubemon without registration", func(t *testing.T) {
		dk := newRegistrationDisabledDynaKube(kubeSystemUUID)
		dk.Spec.KubernetesMonitoring = &kubemon.Spec{}

		settingsClient := settingsmock.NewClient(t)
		settingsClient.EXPECT().GetK8sClusterME(anyCtx, kubeSystemUUID).Return(settings.K8sClusterME{}, nil).Once()

		reconcileTokensAndK8sEntity(t, dk, allScopes, settingsClient)

		assertOptionalScopesAvailable(t, dk)
		assertMEIDConditionNotScopeMissing(t, dk)
	})

	t.Run("kubernetes-monitoring with automatic-kubernetes-api-monitoring disabled", func(t *testing.T) {
		dk := newRegistrationDisabledDynaKube(kubeSystemUUID)
		dk.Annotations = map[string]string{exp.AGAutomaticK8sAPIMonitoringKey: "false"}
		dk.Spec.ActiveGate.Capabilities = []activegate.CapabilityDisplayName{activegate.KubeMonCapability.DisplayName}

		settingsClient := settingsmock.NewClient(t)
		settingsClient.EXPECT().GetK8sClusterME(anyCtx, kubeSystemUUID).Return(settings.K8sClusterME{}, nil).Once()

		reconcileTokensAndK8sEntity(t, dk, allScopes, settingsClient)

		assertOptionalScopesAvailable(t, dk)
		assertMEIDConditionNotScopeMissing(t, dk)
	})

	t.Run("token without settings scopes still reports ScopeMissing", func(t *testing.T) {
		dk := newRegistrationDisabledDynaKube(kubeSystemUUID)
		dk.Spec.KubernetesMonitoring = &kubemon.Spec{}

		reconcileTokensAndK8sEntity(t, dk, requiredScopes, settingsmock.NewClient(t))

		assert.False(t, ptr.Deref(dk.Status.APIToken.AvailableOptionalScopes.SettingsRead, true))
		assert.False(t, ptr.Deref(dk.Status.APIToken.AvailableOptionalScopes.SettingsWrite, true))
		assert.Nil(t, meta.FindStatusCondition(*dk.Conditions(), conditionTypeAPITokenOptionalScopes))

		condition := meta.FindStatusCondition(*dk.Conditions(), "MonitoredEntity")
		require.NotNil(t, condition)
		assert.Equal(t, k8sconditions.OptionalScopeMissingReason, condition.Reason)
	})
}

func TestSetupTokensAndClientForPlatformToken(t *testing.T) {
	fakeClient := fake.NewClient(&corev1.Secret{
		Name:      testName,
		Namespace: testNamespace,
		Data: map[string][]byte{
			token.APIKey: []byte(dttoken.PlatformPrefix + testAPIToken),
		},
	})

	controller := &Controller{
		client:          fakeClient,
		apiReader:       fakeClient,
		dtClientFactory: newClientFactory(&dynatrace.Client{}),
	}

	tests := []struct {
		name string
		dk   *dynakube.DynaKube
	}{
		{
			"first reconcile",
			createDynakubeWithK8SMonitoring(),
		},
		{
			"migrate from classic token",
			func() *dynakube.DynaKube {
				dk := createDynakubeWithK8SMonitoring()
				optionalscope.SetAvailable(dk, tokenclient.ScopeSettingsRead)
				optionalscope.SetAvailable(dk, tokenclient.ScopeSettingsWrite)
				meta.SetStatusCondition(dk.Conditions(), metav1.Condition{Type: conditionTypeAPITokenOptionalScopes, Status: "True", Reason: "Test", Message: "test"})
				meta.SetStatusCondition(dk.Conditions(), metav1.Condition{Type: conditionTypeAPITokenSettingsRead, Status: "True", Reason: "Test", Message: "test"})
				meta.SetStatusCondition(dk.Conditions(), metav1.Condition{Type: conditionTypeAPITokenSettingsWrite, Status: "True", Reason: "Test", Message: "test"})

				return dk
			}(),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dk := test.dk
			_, err := controller.setupTokensAndClient(t.Context(), dk)
			require.NoError(t, err)

			assert.True(t, ptr.Deref(dk.Status.APIToken.Platform, false))
			assert.Nil(t, meta.FindStatusCondition(dk.Status.Conditions, conditionTypeAPITokenOptionalScopes))
			assert.Nil(t, meta.FindStatusCondition(dk.Status.Conditions, conditionTypeAPITokenSettingsRead))
			assert.Nil(t, meta.FindStatusCondition(dk.Status.Conditions, conditionTypeAPITokenSettingsWrite))
			assert.Nil(t, dk.Status.APIToken.AvailableOptionalScopes.SettingsRead)
			assert.Nil(t, dk.Status.APIToken.AvailableOptionalScopes.SettingsWrite)
		})
	}
}

func TestSetupTokensAndClientForConnectionTimeout(t *testing.T) {
	fakeClient := fake.NewClient(&corev1.Secret{
		Name:      testName,
		Namespace: testNamespace,
		Data: map[string][]byte{
			token.APIKey: []byte(testAPIToken),
		},
	})

	dk := &dynakube.DynaKube{
		Name:      testName,
		Namespace: testNamespace,
		Spec:      dynakube.DynaKubeSpec{APIURL: "localhost"},
	}

	t.Run("connection timeout from env var is applied to the underlying http.Client", func(t *testing.T) {
		testCases := []struct {
			envValue string
			timeout  time.Duration
		}{
			{
				envValue: "",
				timeout:  30 * time.Second,
			},
			{
				envValue: "29s",
				timeout:  30 * time.Second,
			},
			{
				envValue: "30s",
				timeout:  30 * time.Second,
			},
			{
				envValue: "15m",
				timeout:  15 * time.Minute,
			},
			{
				envValue: "invalid",
				timeout:  30 * time.Second,
			},
			{
				envValue: "1000000h",
				timeout:  1000000 * time.Hour,
			},
			{
				// exceeds the range of a time.Duration, can't be parsed
				envValue: "10000000h",
				timeout:  30 * time.Second,
			},
		}

		for _, testCase := range testCases {
			if testCase.envValue != "" {
				t.Setenv(k8senv.DTClientConnectionTimeoutEnvVar, testCase.envValue)
			}

			controller := &Controller{
				client:          fakeClient,
				apiReader:       fakeClient,
				dtClientFactory: testDTClientBuilder(t, testCase.timeout),
			}

			_, err := controller.setupTokensAndClient(t.Context(), dk)

			// we just want to make sure that the timeout is applied correctly to the underlying http.Client
			require.Error(t, err)

			var urlErr *url.Error
			require.ErrorAs(t, err, &urlErr)

			assert.Equal(t, "unsupported protocol scheme \"\"", urlErr.Unwrap().Error())
		}
	})
}

func testDTClientBuilder(t *testing.T, timeout time.Duration) dynatrace.ClientFactory {
	return func(ctx context.Context, apiReader client.Reader, dk *dynakube.DynaKube, apiToken, userAgentSuffix string, clientConnectionTimeout time.Duration) (*dynatrace.Client, error) {
		assert.Equal(t, timeout, clientConnectionTimeout)

		return dynatrace.NewClientFromDynakube(ctx, apiReader, dk, apiToken, userAgentSuffix, clientConnectionTimeout)
	}
}

func TestLastErrorFromCondition(t *testing.T) {
	t.Run("status nil => nil returned", func(t *testing.T) {
		dkStatus := &dynakube.DynaKubeStatus{}
		err := lastErrorFromCondition(dkStatus)
		assert.NoError(t, err)
	})
	t.Run("status with token error => error returned", func(t *testing.T) {
		dkStatus := &dynakube.DynaKubeStatus{
			Conditions: []metav1.Condition{
				{
					Type:    dynakube.TokenConditionType,
					Status:  metav1.ConditionTrue,
					Reason:  dynakube.ReasonTokenError,
					Message: testMessage,
				},
			},
		}

		err := lastErrorFromCondition(dkStatus)
		require.Error(t, err)
	})
}

func createFakeControllerAndClients(t *testing.T, tokenScopes []string) *Controller {
	fakeClient := fake.NewClient(createAPISecret())

	mockedTokenClient := tokenclientmock.NewClient(t)
	mockedTokenClient.EXPECT().GetScopes(anyCtx, testAPIToken).Return(tokenScopes, nil)

	return &Controller{
		client:          fakeClient,
		apiReader:       fakeClient,
		dtClientFactory: newClientFactory(&dynatrace.Client{Token: mockedTokenClient}),
	}
}

func createDynakubeWithK8SMonitoring() *dynakube.DynaKube {
	return &dynakube.DynaKube{
		Name:      testName,
		Namespace: testNamespace,
		Annotations: map[string]string{
			"feature.dynatrace.com/automatic-kubernetes-api-monitoring": "true",
		},
		Spec: dynakube.DynaKubeSpec{
			ActiveGate: activegate.Spec{
				Capabilities: []activegate.CapabilityDisplayName{
					activegate.KubeMonCapability.DisplayName,
				},
			},
		},
	}
}

func createAPISecret() *corev1.Secret {
	return &corev1.Secret{
		Name:      testName,
		Namespace: testNamespace,
		Data: map[string][]byte{
			token.APIKey: []byte(testAPIToken),
		},
	}
}

func createCRD(t *testing.T) *apiextensionsv1.CustomResourceDefinition {
	t.Setenv(k8senv.AppVersion, "1.0.0")

	return &apiextensionsv1.CustomResourceDefinition{
		Name: k8scrd.DynaKubeName,
		Labels: map[string]string{
			k8slabel.AppVersionLabel: "1.0.0",
		},
	}
}

func newClientFactory(dtClient *dynatrace.Client) dynatrace.ClientFactory {
	return func(_ context.Context, _ client.Reader, _ *dynakube.DynaKube, _, _ string, _ time.Duration) (*dynatrace.Client, error) {
		return dtClient, nil
	}
}

// newValidatingClientFactory runs the real client setup, so options like proxy and trustedCAs are validated,
// but returns the given client to not talk to a tenant.
func newValidatingClientFactory(dtClient *dynatrace.Client) dynatrace.ClientFactory {
	return func(ctx context.Context, apiReader client.Reader, dk *dynakube.DynaKube, apiToken, userAgentSuffix string, timeout time.Duration) (*dynatrace.Client, error) {
		if _, err := dynatrace.NewClientFromDynakube(ctx, apiReader, dk, apiToken, userAgentSuffix, timeout); err != nil {
			return nil, err
		}

		return dtClient, nil
	}
}

func newErrorClientFactory(err error) dynatrace.ClientFactory {
	return func(_ context.Context, _ client.Reader, _ *dynakube.DynaKube, _, _ string, _ time.Duration) (*dynatrace.Client, error) {
		return nil, err
	}
}

func newRegistrationDisabledDynaKube(kubeSystemUUID string) *dynakube.DynaKube {
	dk := &dynakube.DynaKube{
		Name:      testName,
		Namespace: testNamespace,
		Spec: dynakube.DynaKubeSpec{
			APIURL: testAPIURL,
		},
	}
	dk.Status.KubeSystemUUID = kubeSystemUUID

	return dk
}

func reconcileTokensAndK8sEntity(t *testing.T, dk *dynakube.DynaKube, tokenScopes []string, settingsClient *settingsmock.Client) {
	t.Helper()

	tokenClient := tokenclientmock.NewClient(t)
	tokenClient.EXPECT().GetScopes(anyCtx, testAPIToken).Return(tokenScopes, nil)

	fakeClient := fake.NewClient(createAPISecret())
	controller := &Controller{
		client:              fakeClient,
		apiReader:           fakeClient,
		dtClientFactory:     newClientFactory(&dynatrace.Client{Token: tokenClient, Settings: settingsClient}),
		k8sEntityReconciler: k8sentity.NewReconciler(),
	}

	dtClient, err := controller.setupTokensAndClient(t.Context(), dk)
	require.NoError(t, err)

	err = controller.k8sEntityReconciler.Reconcile(t.Context(), dtClient.Settings, dk)
	require.NoError(t, err)
}

func assertOptionalScopesAvailable(t *testing.T, dk *dynakube.DynaKube) {
	t.Helper()

	assert.True(t, ptr.Deref(dk.Status.APIToken.AvailableOptionalScopes.SettingsRead, false))
	assert.True(t, ptr.Deref(dk.Status.APIToken.AvailableOptionalScopes.SettingsWrite, false))
}

func assertMEIDConditionNotScopeMissing(t *testing.T, dk *dynakube.DynaKube) {
	t.Helper()

	condition := meta.FindStatusCondition(*dk.Conditions(), "MonitoredEntity")
	require.NotNil(t, condition)
	assert.NotEqual(t, k8sconditions.OptionalScopeMissingReason, condition.Reason)
	assert.Empty(t, dk.Status.KubernetesClusterMEID)
}
