// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package injection

import (
	"context"
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/activegate"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/metadataenrichment"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/injection/namespace/bootstrapperconfig"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8scontainer"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	"github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/annotations"
	dtwebhook "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator"
	webhookmock "github.com/Dynatrace/dynatrace-operator/test/mocks/pkg/webhook/mutation/pod/mutator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var anyCtx = mock.MatchedBy(func(context.Context) bool { return true })

func TestHandleImpl(t *testing.T) {
	initSecret := &corev1.Secret{
		Name:      consts.BootstrapperInitSecretName,
		Namespace: testNamespaceName,
	}

	certsSecret := &corev1.Secret{
		Name:      consts.BootstrapperInitCertsSecretName,
		Namespace: testNamespaceName,
	}

	t.Run("no init secret + no init secret source => no injection + only annotation", func(t *testing.T) {
		oaMutator := webhookmock.NewMutator(t)
		oaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(true).Once()

		metaMutator := webhookmock.NewMutator(t)
		metaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(false).Once()

		h := createTestHandler(oaMutator, metaMutator)

		request := createTestMutationRequest(t, getTestDynakube())

		err := h.Handle(request)
		require.NoError(t, err)

		assert.Equal(t, "false", request.Pod.Annotations[dtwebhook.AnnotationDynatraceInjected])
		assert.Equal(t, NoBootstrapperConfigReason, request.Pod.Annotations[dtwebhook.AnnotationDynatraceReason])
	})

	t.Run("non-routing ActiveGate => certs secret not required => inject", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
		dk.Spec.ActiveGate = activegate.Spec{
			Capabilities: []activegate.CapabilityDisplayName{
				activegate.KubeMonCapability.DisplayName,
			},
		}
		request := createTestMutationRequest(t, dk)

		source := &corev1.Secret{
			Name:      bootstrapperconfig.GetSourceConfigSecretName(request.DynaKube.Name),
			Namespace: request.DynaKube.Namespace,
			Data:      map[string][]byte{"data": []byte("beep")},
		}

		oaMutator := webhookmock.NewMutator(t)
		oaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(true).Twice()
		oaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()

		metaMutator := webhookmock.NewMutator(t)
		metaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(true).Once()
		metaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()

		wh := createTestHandler(oaMutator, metaMutator, source)

		err := wh.Handle(request)
		require.NoError(t, err)

		var replicatedCerts corev1.Secret

		err = wh.apiReader.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitCertsSecretName, Namespace: request.Namespace.Name}, &replicatedCerts)
		require.Error(t, err)

		assert.Equal(t, "true", request.Pod.Annotations[dtwebhook.AnnotationDynatraceInjected])
		assert.NotContains(t, request.Pod.Annotations, dtwebhook.AnnotationDynatraceReason)
	})

	t.Run("no init secret and no certs + source (both) => replicate (both) + inject", func(t *testing.T) {
		dk := getTestDynakube()
		dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
		dk.Spec.ActiveGate = activegate.Spec{
			Capabilities: []activegate.CapabilityDisplayName{
				activegate.RoutingCapability.DisplayName,
			},
			TLSSecretName: "ag-certs",
		}
		request := createTestMutationRequest(t, dk)

		source := &corev1.Secret{
			Name:      bootstrapperconfig.GetSourceConfigSecretName(request.DynaKube.Name),
			Namespace: request.DynaKube.Namespace,
			Data:      map[string][]byte{"data": []byte("beep")},
		}
		sourceCerts := &corev1.Secret{
			Name:      bootstrapperconfig.GetSourceCertsSecretName(request.DynaKube.Name),
			Namespace: request.DynaKube.Namespace,
			Data:      map[string][]byte{"certs": []byte("very secure")},
		}

		oaMutator := webhookmock.NewMutator(t)
		oaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(true).Twice()
		oaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()

		metaMutator := webhookmock.NewMutator(t)
		metaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(true).Once()
		metaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()

		wh := createTestHandler(oaMutator, metaMutator, source, sourceCerts)

		err := wh.Handle(request)
		require.NoError(t, err)

		var replicated corev1.Secret
		err = wh.apiReader.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitSecretName, Namespace: request.Namespace.Name}, &replicated)
		require.NoError(t, err)
		assert.Equal(t, source.Data, replicated.Data)

		var replicatedCerts corev1.Secret
		err = wh.apiReader.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitCertsSecretName, Namespace: request.Namespace.Name}, &replicatedCerts)
		require.NoError(t, err)
		assert.Equal(t, sourceCerts.Data, replicatedCerts.Data)

		assert.Equal(t, "true", request.Pod.Annotations[dtwebhook.AnnotationDynatraceInjected])
		assert.NotContains(t, request.Pod.Annotations, dtwebhook.AnnotationDynatraceReason)
	})

	t.Run("no init and no certs, but don't replicate certs because we don't need it (AG is not enabled)", func(t *testing.T) {
		request := createTestMutationRequest(t, getTestDynakube())

		source := &corev1.Secret{
			Name:      bootstrapperconfig.GetSourceConfigSecretName(request.DynaKube.Name),
			Namespace: request.DynaKube.Namespace,
			Data:      map[string][]byte{"data": []byte("beep")},
		}

		sourceCerts := &corev1.Secret{
			Name:      bootstrapperconfig.GetSourceCertsSecretName(request.DynaKube.Name),
			Namespace: request.DynaKube.Namespace,
			Data:      map[string][]byte{"certs": []byte("very secure")},
		}

		oaMutator := webhookmock.NewMutator(t)
		oaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(true).Twice()
		oaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()

		metaMutator := webhookmock.NewMutator(t)
		metaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(true).Once()
		metaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()

		wh := createTestHandler(oaMutator, metaMutator, source, sourceCerts)

		err := wh.Handle(request)
		require.NoError(t, err)

		var replicated corev1.Secret
		err = wh.apiReader.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitSecretName, Namespace: request.Namespace.Name}, &replicated)
		require.NoError(t, err)
		assert.Equal(t, source.Data, replicated.Data)

		var replicatedCerts corev1.Secret
		err = wh.apiReader.Get(t.Context(), client.ObjectKey{Name: consts.BootstrapperInitCertsSecretName, Namespace: request.Namespace.Name}, &replicatedCerts)
		require.Error(t, err)
		require.True(t, k8sErrors.IsNotFound(err))
		assert.Empty(t, replicatedCerts.Data)

		isInjected, ok := request.Pod.Annotations[dtwebhook.AnnotationDynatraceInjected]
		require.True(t, ok)
		assert.Equal(t, "true", isInjected)

		_, ok = request.Pod.Annotations[dtwebhook.AnnotationDynatraceReason]
		require.False(t, ok)
	})

	t.Run("happy path", func(t *testing.T) {
		oaMutator := webhookmock.NewMutator(t)
		oaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(true).Twice()
		oaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()

		metaMutator := webhookmock.NewMutator(t)
		metaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(true).Once()
		metaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()

		h := createTestHandler(oaMutator, metaMutator, initSecret, certsSecret)

		request := createTestMutationRequest(t, getTestDynakube())

		err := h.Handle(request)
		require.NoError(t, err)

		assert.Equal(t, "true", request.Pod.Annotations[dtwebhook.AnnotationDynatraceInjected])
		assert.NotContains(t, request.Pod.Annotations, dtwebhook.AnnotationDynatraceReason)

		installContainer := k8scontainer.FindInitInPodSpec(&request.Pod.Spec, dtwebhook.InstallContainerName)
		require.NotNil(t, installContainer)
		assert.NotEmpty(t, installContainer.Args)
	})

	t.Run("happy path - reinvoke", func(t *testing.T) {
		oaMutator := webhookmock.NewMutator(t)
		oaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(true).Twice()
		oaMutator.EXPECT().Reinvoke(anyCtx, mock.Anything).Return(true).Once()

		metaMutator := webhookmock.NewMutator(t)
		metaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(false).Once()

		h := createTestHandler(oaMutator, metaMutator, initSecret, certsSecret)

		request := createTestMutationRequestWithInjectedPod(t, getTestDynakube())

		err := h.Handle(request)
		require.NoError(t, err)
	})
}

func createTestMutationRequestWithInjectedPod(t *testing.T, dk *dynakube.DynaKube) *dtwebhook.MutationRequest {
	t.Helper()

	return dtwebhook.NewMutationRequest(t.Context(), getTestNamespace(), nil, getInjectedPod(t), dk)
}

func getInjectedPod(t *testing.T) *corev1.Pod {
	t.Helper()

	pod := &corev1.Pod{
		Name:      testPodName,
		Namespace: testNamespaceName,
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{
					Name:            "container",
					Image:           "alpine",
					SecurityContext: getTestSecurityContext(),
				},
			},
			InitContainers: []corev1.Container{
				{
					Name:  "init-container",
					Image: "alpine",
				},
			},
			Volumes: []corev1.Volume{
				{
					Name:     "volume",
					EmptyDir: &corev1.EmptyDirVolumeSource{},
				},
			},
		},
	}

	h := createTestHandler(webhookmock.NewMutator(t), webhookmock.NewMutator(t))

	installContainer := h.createInitContainerBase(t.Context(), pod, getTestDynakube())
	pod.Spec.InitContainers = append(pod.Spec.InitContainers, *installContainer)

	return pod
}

// TestHandleImpl_enablementPermutations covers every combination of the inputs of the early-return guards in Handle:
//   - dynakube level: IsAppInjectionNeeded, MetadataEnrichment.IsEnabled
//   - pod level: metaMutator.IsEnabled, oaMutator.IsEnabled
func TestHandleImpl_enablementPermutations(t *testing.T) {
	initSecret := &corev1.Secret{
		Name:      consts.BootstrapperInitSecretName,
		Namespace: testNamespaceName,
	}

	type enablementOutcome int

	const (
		// no annotation at all, the mutators are not even asked
		silentlySkipped enablementOutcome = iota
		// injected=false with NoMutationNeeded, nothing is mutated
		noMutationNeeded
		// injected=true, metaMutator always mutates, oaMutator only if it is enabled
		injected
	)

	tests := []struct {
		name               string
		appInjection       bool
		metadataEnrichment bool
		metaMutatorEnabled bool
		oaMutatorEnabled   bool
		expected           enablementOutcome
	}{
		// dynakube level disabled => the pod level is irrelevant
		{"dk disabled, no mutator enabled", false, false, false, false, silentlySkipped},
		{"dk disabled, only oa mutator enabled", false, false, false, true, silentlySkipped},
		{"dk disabled, only meta mutator enabled", false, false, true, false, silentlySkipped},
		{"dk disabled, both mutators enabled", false, false, true, true, silentlySkipped},

		// only app injection on at the dynakube level
		{"app injection only, no mutator enabled", true, false, false, false, noMutationNeeded},
		{"app injection only, only oa mutator enabled", true, false, false, true, injected},
		{"app injection only, only meta mutator enabled", true, false, true, false, injected},
		{"app injection only, both mutators enabled", true, false, true, true, injected},

		// only metadata enrichment on at the dynakube level
		{"metadata enrichment only, no mutator enabled", false, true, false, false, noMutationNeeded},
		{"metadata enrichment only, only oa mutator enabled", false, true, false, true, injected},
		{"metadata enrichment only, only meta mutator enabled", false, true, true, false, injected},
		{"metadata enrichment only, both mutators enabled", false, true, true, true, injected},

		// app injection and metadata enrichment on at the dynakube level
		{"app injection and metadata enrichment, no mutator enabled", true, true, false, false, noMutationNeeded},
		{"app injection and metadata enrichment, only oa mutator enabled", true, true, false, true, injected},
		{"app injection and metadata enrichment, only meta mutator enabled", true, true, true, false, injected},
		{"app injection and metadata enrichment, both mutators enabled", true, true, true, true, injected},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dk := getTestDynakube()
			dk.Spec.OneAgent = oneagent.Spec{}

			if tt.appInjection {
				dk.Spec.OneAgent = getCloudNativeSpec()
			}

			dk.Spec.MetadataEnrichment = metadataenrichment.Spec{Enabled: new(tt.metadataEnrichment)}

			// the mocks are strict: calls that are not set up here fail the test
			oaMutator := webhookmock.NewMutator(t)
			metaMutator := webhookmock.NewMutator(t)

			if tt.expected != silentlySkipped {
				oaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(tt.oaMutatorEnabled).Maybe()
				metaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(tt.metaMutatorEnabled).Maybe()
			}

			if tt.expected == injected {
				metaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()

				if tt.oaMutatorEnabled {
					oaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()
				}
			}

			h := createTestHandler(oaMutator, metaMutator, initSecret)
			request := createTestMutationRequest(t, dk)

			require.NoError(t, h.Handle(request))

			installContainer := k8scontainer.FindInitInPodSpec(&request.Pod.Spec, dtwebhook.InstallContainerName)

			switch tt.expected {
			case silentlySkipped:
				assert.NotContains(t, request.Pod.Annotations, dtwebhook.AnnotationDynatraceInjected)
				assert.NotContains(t, request.Pod.Annotations, dtwebhook.AnnotationDynatraceReason)
				assert.Nil(t, installContainer)
			case noMutationNeeded:
				assert.Equal(t, "false", request.Pod.Annotations[dtwebhook.AnnotationDynatraceInjected])
				assert.Equal(t, NoMutationNeededReason, request.Pod.Annotations[dtwebhook.AnnotationDynatraceReason])
				assert.Nil(t, installContainer)
			case injected:
				assert.Equal(t, "true", request.Pod.Annotations[dtwebhook.AnnotationDynatraceInjected])
				assert.NotContains(t, request.Pod.Annotations, dtwebhook.AnnotationDynatraceReason)
				assert.NotNil(t, installContainer)
			}
		})
	}
}

func TestSetDynatraceInjectedAnnotation(t *testing.T) {
	t.Run("add annotation", func(t *testing.T) {
		request := &dtwebhook.MutationRequest{
			BaseRequest: &dtwebhook.BaseRequest{
				Pod: &corev1.Pod{},
			},
		}

		annotations.SetInjected(request, dtwebhook.AnnotationDynatraceInjected, dtwebhook.AnnotationDynatraceReason)

		require.Len(t, request.Pod.Annotations, 1)
		assert.Equal(t, "true", request.Pod.Annotations[dtwebhook.AnnotationDynatraceInjected])
	})

	t.Run("remove reason annotation", func(t *testing.T) {
		request := &dtwebhook.MutationRequest{
			BaseRequest: &dtwebhook.BaseRequest{
				Pod: &corev1.Pod{
					Annotations: map[string]string{
						dtwebhook.AnnotationDynatraceReason: "beep",
					},
				},
			},
		}

		annotations.SetInjected(request, dtwebhook.AnnotationDynatraceInjected, dtwebhook.AnnotationDynatraceReason)

		require.Len(t, request.Pod.Annotations, 1)
		assert.Equal(t, "true", request.Pod.Annotations[dtwebhook.AnnotationDynatraceInjected])
	})
}

func createTestMutationRequest(t *testing.T, dk *dynakube.DynaKube) *dtwebhook.MutationRequest {
	t.Helper()

	return dtwebhook.NewMutationRequest(t.Context(), getTestNamespace(), nil, getTestPod(), dk)
}

func getTestNamespace() *corev1.Namespace {
	return &corev1.Namespace{
		Name: testNamespaceName,
		Labels: map[string]string{
			dtwebhook.InjectionInstanceLabel: testDynakubeName,
		},
	}
}

func TestMutateInjectPullSecretReferenceFF(t *testing.T) {
	testCases := []struct {
		name             string
		customPullSecret string
		annotations      map[string]string
		helmEnv          string
		podRefs          []corev1.LocalObjectReference
		refs             []corev1.LocalObjectReference
	}{
		{
			name:             "ff disabled",
			customPullSecret: "cr",
			helmEnv:          "helm",
			refs:             []corev1.LocalObjectReference{},
		},
		{
			name:             "ff enabled, CR customPullSecret",
			customPullSecret: "cr",
			annotations:      map[string]string{exp.InjectPullSecretReferenceKey: "true"},
			refs:             []corev1.LocalObjectReference{{Name: "cr"}},
		},
		{
			name:        "ff enabled, Helm customPullSecret",
			annotations: map[string]string{exp.InjectPullSecretReferenceKey: "true"},
			helmEnv:     "helm",
			refs:        []corev1.LocalObjectReference{{Name: "helm"}},
		},
		{
			name:             "ff enabled, CR and Helm customPullSecrets",
			annotations:      map[string]string{exp.InjectPullSecretReferenceKey: "true"},
			customPullSecret: "cr",
			helmEnv:          "helm",
			refs:             []corev1.LocalObjectReference{{Name: "cr"}, {Name: "helm"}},
		},
		{
			name:             "ff enabled, CR and Helm customPullSecrets, no duplication",
			annotations:      map[string]string{exp.InjectPullSecretReferenceKey: "true"},
			customPullSecret: "cr",
			helmEnv:          "helm",
			podRefs:          []corev1.LocalObjectReference{{Name: "cr"}},
			refs:             []corev1.LocalObjectReference{{Name: "cr"}, {Name: "helm"}},
		},
		{
			name:             "oaMutator disabled, ff enabled, CR and Helm customPullSecrets, no duplication",
			annotations:      map[string]string{exp.InjectPullSecretReferenceKey: "true"},
			customPullSecret: "cr",
			helmEnv:          "helm",
			podRefs:          []corev1.LocalObjectReference{{Name: "cr"}},
			refs:             []corev1.LocalObjectReference{{Name: "cr"}, {Name: "helm"}},
		},
	}

	assertPullSecrets := func(t *testing.T, podImagePullSecrets []corev1.LocalObjectReference, references ...corev1.LocalObjectReference) {
		assert.Len(t, podImagePullSecrets, len(references))
		for _, ref := range references {
			assert.Contains(t, podImagePullSecrets, ref)
		}
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			oaMutator := webhookmock.NewMutator(t)
			oaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(true).Once()
			oaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()

			metaMutator := webhookmock.NewMutator(t)
			metaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()

			h := createTestHandler(oaMutator, metaMutator)

			request := createTestMutationRequest(t, getTestDynakube())
			request.DynaKube.Annotations = tc.annotations
			request.DynaKube.Spec.CustomPullSecret = tc.customPullSecret

			if tc.helmEnv != "" {
				t.Setenv(k8senv.DTOperatorPullSecretEnvName, tc.helmEnv)
			}

			request.Pod.Spec.ImagePullSecrets = tc.podRefs

			err := h.handlePodMutation(request)
			require.NoError(t, err)

			assertPullSecrets(t, request.Pod.Spec.ImagePullSecrets, tc.refs...)
		})
	}
}

func TestMutateInjectionPullSecretReplicationFF(t *testing.T) {
	testCases := []struct {
		name             string
		customPullSecret string
		annotations      map[string]string
		helmEnv          string
		podRefs          []corev1.LocalObjectReference
		refs             []corev1.LocalObjectReference
	}{
		{
			name:             "ff disabled",
			customPullSecret: "cr",
			helmEnv:          "helm",
			refs:             []corev1.LocalObjectReference{},
		},
		{
			name:             "ff enabled, CR customPullSecret",
			customPullSecret: "cr",
			annotations:      map[string]string{exp.InjectionPullSecretReplicationKey: "true"},
			refs:             []corev1.LocalObjectReference{{Name: consts.BootstrapperPullSecretName}},
		},
		{
			name:        "ff enabled, Helm customPullSecret",
			annotations: map[string]string{exp.InjectionPullSecretReplicationKey: "true"},
			helmEnv:     "helm",
			refs:        []corev1.LocalObjectReference{{Name: consts.BootstrapperPullSecretName}},
		},
		{
			name:             "ff enabled, CR and Helm customPullSecrets",
			annotations:      map[string]string{exp.InjectionPullSecretReplicationKey: "true"},
			customPullSecret: "cr",
			helmEnv:          "helm",
			refs:             []corev1.LocalObjectReference{{Name: consts.BootstrapperPullSecretName}},
		},
		{
			name: "ff enabled, CR and Helm customPullSecrets, the ff takes precedence over \"inject-pull-secret-reference\" ff",
			annotations: map[string]string{
				exp.InjectPullSecretReferenceKey:      "true",
				exp.InjectionPullSecretReplicationKey: "true",
			},
			customPullSecret: "cr",
			helmEnv:          "helm",
			refs:             []corev1.LocalObjectReference{{Name: consts.BootstrapperPullSecretName}},
		},
	}

	assertPullSecrets := func(t *testing.T, podImagePullSecrets []corev1.LocalObjectReference, references ...corev1.LocalObjectReference) {
		assert.Len(t, podImagePullSecrets, len(references))
		for _, ref := range references {
			assert.Contains(t, podImagePullSecrets, ref)
		}
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			oaMutator := webhookmock.NewMutator(t)
			oaMutator.EXPECT().IsEnabled(anyCtx, mock.Anything).Return(true).Once()
			oaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()

			metaMutator := webhookmock.NewMutator(t)
			metaMutator.EXPECT().Mutate(mock.Anything).Return(nil).Once()

			h := createTestHandler(oaMutator, metaMutator)

			request := createTestMutationRequest(t, getTestDynakube())
			request.DynaKube.Annotations = tc.annotations
			request.DynaKube.Spec.CustomPullSecret = tc.customPullSecret

			if tc.helmEnv != "" {
				t.Setenv(k8senv.DTOperatorPullSecretEnvName, tc.helmEnv)
			}

			request.Pod.Spec.ImagePullSecrets = tc.podRefs

			err := h.handlePodMutation(request)
			require.NoError(t, err)

			assertPullSecrets(t, request.Pod.Spec.ImagePullSecrets, tc.refs...)
		})
	}
}
