// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package oneagent

import (
	"testing"

	"github.com/Dynatrace/dynatrace-bootstrapper/cmd/k8sinit/configure"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	dtwebhook "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestIsEnabled(t *testing.T) {
	matchLabels := map[string]string{
		"match": "me",
	}

	type testCase struct {
		title   string
		podMods func(*corev1.Pod)
		nsMods  func(*corev1.Namespace)
		dkMods  func(*dynakube.DynaKube)
		enabled bool
	}

	cases := []testCase{
		{
			title:   "nothing enabled => not enabled",
			podMods: func(p *corev1.Pod) {},
			nsMods:  func(n *corev1.Namespace) {},
			dkMods:  func(dk *dynakube.DynaKube) {},
			enabled: false,
		},
		{
			title:   "only OA enabled => enabled",
			podMods: func(p *corev1.Pod) {},
			nsMods:  func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
			},
			enabled: true,
		},
		{
			title:   "OA enabled + FF enabled => enabled",
			podMods: func(p *corev1.Pod) {},
			nsMods:  func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
				dk.Annotations = map[string]string{
					exp.InjectionAutomaticKey: "true",
				}
			},
			enabled: true,
		},
		{
			title:   "OA enabled + auto-inject false + no pod annotation => disabled",
			podMods: func(p *corev1.Pod) {},
			nsMods:  func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
				dk.Annotations = map[string]string{
					exp.InjectionAutomaticKey: "false",
				}
			},
			enabled: false,
		},
		{
			title: "OA enabled + auto-inject false + pod annotation => enabled",
			podMods: func(p *corev1.Pod) {
				p.Annotations = map[string]string{
					AnnotationInject: "true",
				}
			},
			nsMods: func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
				dk.Annotations = map[string]string{
					exp.InjectionAutomaticKey: "false",
				}
			},
			enabled: true,
		},
		{
			title: "OA enabled + auto-inject false + pod annotation false => disabled",
			podMods: func(p *corev1.Pod) {
				p.Annotations = map[string]string{
					AnnotationInject: "false",
				}
			},
			nsMods: func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
				dk.Annotations = map[string]string{
					exp.InjectionAutomaticKey: "false",
				}
			},
			enabled: false,
		},
		{
			title: "OA disable + auto-inject true => disabled",
			podMods: func(p *corev1.Pod) {
				p.Annotations = map[string]string{
					AnnotationInject: "true",
				}
			},
			nsMods:  func(n *corev1.Namespace) {},
			dkMods:  func(dk *dynakube.DynaKube) {},
			enabled: false,
		},
		{
			title:   "OA enabled + labels not match => disabled",
			podMods: func(p *corev1.Pod) {},
			nsMods:  func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
				dk.Spec.OneAgent.ApplicationMonitoring.NamespaceSelector = metav1.LabelSelector{
					MatchLabels: matchLabels,
				}
			},
			enabled: false,
		},
		{
			title:   "OA enabled + labels match => enabled",
			podMods: func(p *corev1.Pod) {},
			nsMods: func(n *corev1.Namespace) {
				n.Labels = matchLabels
			},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
				dk.Spec.OneAgent.ApplicationMonitoring.NamespaceSelector = metav1.LabelSelector{
					MatchLabels: matchLabels,
				}
			},
			enabled: true,
		},
		{
			title: "OA enabled + labels match + pod annotation => enabled",
			podMods: func(p *corev1.Pod) {
				p.Annotations = map[string]string{
					AnnotationInject: "true",
				}
			},
			nsMods: func(n *corev1.Namespace) {
				n.Labels = matchLabels
			},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
				dk.Spec.OneAgent.ApplicationMonitoring.NamespaceSelector = metav1.LabelSelector{
					MatchLabels: matchLabels,
				}
			},
			enabled: true,
		},
		{
			title: "OA enabled + labels not match => disabled",
			podMods: func(p *corev1.Pod) {
				p.Annotations = map[string]string{
					AnnotationInject: "true",
				}
			},
			nsMods: func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
				dk.Spec.OneAgent.ApplicationMonitoring.NamespaceSelector = metav1.LabelSelector{
					MatchLabels: matchLabels,
				}
			},
			enabled: false,
		},
	}
	for _, test := range cases {
		t.Run(test.title, func(t *testing.T) {
			pod := &corev1.Pod{}
			test.podMods(pod)

			ns := &corev1.Namespace{}
			test.nsMods(ns)

			dk := &dynakube.DynaKube{}
			test.dkMods(dk)

			req := &dtwebhook.MutationRequest{BaseRequest: &dtwebhook.BaseRequest{Pod: pod, DynaKube: dk, Namespace: ns}}

			assert.Equal(t, test.enabled, IsEnabled(req.BaseRequest))
		})
	}
}

func TestValidateInstallPath(t *testing.T) {
	t.Run("can't be just root", func(t *testing.T) {
		require.Error(t, validateInstallPath("/"))
	})

	t.Run("relative install path is rejected", func(t *testing.T) {
		require.Error(t, validateInstallPath("relative/path"))
	})

	t.Run("install path with separator is rejected", func(t *testing.T) {
		for _, path := range []string{
			"/valid/path,/injected/path",
			"/valid/path:/other",
			"/valid/path\x00/other",
		} {
			require.Error(t, validateInstallPath(path))
		}
	})

	t.Run("install path with whitespace is rejected", func(t *testing.T) {
		for _, path := range []string{
			"/valid/path\n/injected/path",
			"/valid/path\r/other",
			"/valid/path\t/other",
			"/valid/path\x00/other",
		} {
			require.Error(t, validateInstallPath(path))
		}
	})

	t.Run("unclean install path is rejected", func(t *testing.T) {
		require.Error(t, validateInstallPath("/valid/../path"))
	})

	// Valid but rejected: spaces in paths are indistinguishable from
	// whitespace separators in ld.so.preload, so we treat them as invalid.
	t.Run("path with space is rejected despite being a valid linux path", func(t *testing.T) {
		require.Error(t, validateInstallPath("/opt/my agent/dynatrace"))
	})
}

func TestMutate(t *testing.T) {
	mut := NewMutator()

	t.Run("success", func(t *testing.T) {
		request := createTestMutationRequestWithoutInjectedContainers(t)

		original := createTestMutationRequestWithoutInjectedContainers(t)
		err := mut.Mutate(request)
		require.NoError(t, err)
		// update install container
		assert.NotEqual(t, original.InstallContainer, request.InstallContainer)

		for i := range request.Pod.Spec.Containers {
			// update each container
			assert.NotEqual(t, original.Pod.Spec.Containers[i], request.Pod.Spec.Containers[i])

			assert.True(t, containerIsInjected(request.Pod.Spec.Containers[i], nil))
		}

		assert.True(t, mut.IsInjected(t.Context(), request.BaseRequest))
	})
	t.Run("install-path respected", func(t *testing.T) {
		expectedInstallPath := "/my-install"
		request := createTestMutationRequestWithoutInjectedContainers(t)
		request.Pod.Annotations = map[string]string{
			AnnotationInstallPath: expectedInstallPath,
		}

		err := mut.Mutate(request)
		require.NoError(t, err)

		assert.Contains(t, request.InstallContainer.Args, "--"+configure.InstallPathFlag+"="+expectedInstallPath)

		for _, c := range request.Pod.Spec.Containers {
			preload := k8senv.Find(c.Env, PreloadEnv)
			require.NotNil(t, preload)
			assert.Contains(t, preload.Value, expectedInstallPath)
		}

		assert.True(t, mut.IsInjected(t.Context(), request.BaseRequest))
	})
	t.Run("no change => no update", func(t *testing.T) {
		request := createTestMutationRequestWithoutInjectedContainers(t)
		for i := range request.Pod.Spec.Containers {
			addVolumeMounts(&request.Pod.Spec.Containers[i], "test", false)
		}

		err := mut.Mutate(request)
		require.NoError(t, err)

		assert.True(t, mut.IsInjected(t.Context(), request.BaseRequest))
	})

	t.Run("install-path with separator => error", func(t *testing.T) {
		request := createTestMutationRequestWithoutInjectedContainers(t)
		request.Pod.Annotations = map[string]string{
			AnnotationInstallPath: "my:install",
		}

		err := mut.Mutate(request)
		require.ErrorAs(t, err, new(dtwebhook.MutatorError))
		assert.False(t, mut.IsInjected(t.Context(), request.BaseRequest))
	})

	t.Run("install-path with whitespace => error", func(t *testing.T) {
		request := createTestMutationRequestWithoutInjectedContainers(t)
		request.Pod.Annotations = map[string]string{
			AnnotationInstallPath: "my install",
		}

		err := mut.Mutate(request)
		require.ErrorAs(t, err, new(dtwebhook.MutatorError))
		assert.False(t, mut.IsInjected(t.Context(), request.BaseRequest))
	})

	t.Run("no tenantUUID + cloudnative => error", func(t *testing.T) {
		request := createTestMutationRequestWithoutInjectedContainers(t)
		request.DynaKube.Spec.OneAgent.CloudNativeFullStack = &oneagent.CloudNativeFullStackSpec{}

		err := mut.Mutate(request)
		require.Error(t, err)

		assert.False(t, mut.IsInjected(t.Context(), request.BaseRequest))
	})

	t.Run("tenantUUID + cloudnative => update", func(t *testing.T) {
		request := createTestMutationRequestWithoutInjectedContainers(t)
		request.DynaKube.Spec.OneAgent.CloudNativeFullStack = &oneagent.CloudNativeFullStackSpec{}
		request.DynaKube.Status.OneAgent.ConnectionInfo.TenantUUID = "example"
		request.DynaKube.Status.CodeModules.Version = "1.2.3"

		err := mut.Mutate(request)
		require.NoError(t, err)

		assert.True(t, mut.IsInjected(t.Context(), request.BaseRequest))
	})
}

func TestReinvoke(t *testing.T) {
	mut := NewMutator()

	t.Run("success", func(t *testing.T) {
		request := createTestMutationRequestWithInjectedContainers(t)

		original := createTestMutationRequestWithInjectedContainers(t)
		updated := mut.Reinvoke(t.Context(), request.ToReinvocationRequest())
		require.True(t, updated)

		// no update to install container
		assert.Equal(t, original.InstallContainer, request.InstallContainer)

		for i := range request.Pod.Spec.Containers {
			// only update not-injected
			if containerIsInjected(original.Pod.Spec.Containers[i], nil) {
				assert.Equal(t, original.Pod.Spec.Containers[i], request.Pod.Spec.Containers[i])
			} else {
				assert.NotEqual(t, original.Pod.Spec.Containers[i], request.Pod.Spec.Containers[i])
			}

			assert.True(t, containerIsInjected(request.Pod.Spec.Containers[i], nil))
		}
	})

	t.Run("install-path respected", func(t *testing.T) {
		expectedInstallPath := "/my-install"
		request := createTestMutationRequestWithoutInjectedContainers(t)
		request.Pod.Annotations = map[string]string{
			AnnotationInstallPath: expectedInstallPath,
		}

		updated := mut.Reinvoke(t.Context(), request.ToReinvocationRequest())
		require.True(t, updated)

		for _, c := range request.Pod.Spec.Containers {
			preload := k8senv.Find(c.Env, PreloadEnv)
			require.NotNil(t, preload)
			assert.Contains(t, preload.Value, expectedInstallPath)
		}
	})

	t.Run("no change => no update", func(t *testing.T) {
		request := createTestMutationRequestWithoutInjectedContainers(t)
		for i := range request.Pod.Spec.Containers {
			addVolumeMounts(&request.Pod.Spec.Containers[i], "test", false)
		}

		updated := mut.Reinvoke(t.Context(), request.ToReinvocationRequest())
		require.False(t, updated)
	})

	t.Run("incorrect install-path => no update", func(t *testing.T) {
		request := createTestMutationRequestWithoutInjectedContainers(t)
		request.Pod.Annotations = map[string]string{
			AnnotationInstallPath: "my install",
		}

		updated := mut.Reinvoke(t.Context(), request.ToReinvocationRequest())
		require.False(t, updated)
	})
}

func TestMutateInjectPullSecretReferenceFF(t *testing.T) {
	mut := NewMutator()

	testCases := []struct {
		name             string
		customPullSecret string
		annotations      map[string]string
		helmEnv          string
		podRefs          []corev1.LocalObjectReference

		refs []corev1.LocalObjectReference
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
			annotations:      map[string]string{exp.InjectPullSecretReference: "true"},
			refs:             []corev1.LocalObjectReference{{Name: "cr"}},
		},
		{
			name:        "ff enabled, Helm customPullSecret",
			annotations: map[string]string{exp.InjectPullSecretReference: "true"},
			helmEnv:     "helm",
			refs:        []corev1.LocalObjectReference{{Name: "helm"}},
		},
		{
			name:             "ff enabled, CR and Helm customPullSecrets",
			annotations:      map[string]string{exp.InjectPullSecretReference: "true"},
			customPullSecret: "cr",
			helmEnv:          "helm",
			refs:             []corev1.LocalObjectReference{{Name: "cr"}, {Name: "helm"}},
		},
		{
			name:             "ff enabled, CR and Helm customPullSecrets, no duplication",
			annotations:      map[string]string{exp.InjectPullSecretReference: "true"},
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
			request := createTestMutationRequestWithoutInjectedContainers(t)
			request.DynaKube.Annotations = tc.annotations
			request.DynaKube.Spec.CustomPullSecret = tc.customPullSecret
			if tc.helmEnv != "" {
				t.Setenv(k8senv.DTOperatorPullSecretEnvName, tc.helmEnv)
			}
			request.Pod.Spec.ImagePullSecrets = tc.podRefs

			err := mut.Mutate(request)
			require.NoError(t, err)

			assertPullSecrets(t, request.Pod.Spec.ImagePullSecrets, tc.refs...)
		})
	}
}

func TestAddOneAgentToContainer(t *testing.T) {
	kubeSystemUUID := "my uuid"
	networkZone := "my zone"
	installPath := "install/path"

	t.Run("add everything", func(t *testing.T) {
		container := &corev1.Container{}

		baseReq := &dtwebhook.BaseRequest{
			DynaKube: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					OneAgent:    oneagent.Spec{ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{}},
					NetworkZone: networkZone,
				},
				Status: dynakube.DynaKubeStatus{
					KubeSystemUUID: kubeSystemUUID,
				},
			},
		}
		addVolumeMounts(container, installPath, isImageVolume(baseReq))
		addOneAgentEnvsToContainer(baseReq.DynaKube, container, &corev1.Namespace{}, installPath, "")

		assert.Len(t, container.VolumeMounts, 2) // preload,bin

		dtMetaEnv := k8senv.Find(container.Env, DynatraceMetadataEnv)
		require.NotNil(t, dtMetaEnv)
		assert.Contains(t, dtMetaEnv.Value, kubeSystemUUID)

		dtZoneEnv := k8senv.Find(container.Env, NetworkZoneEnv)
		require.NotNil(t, dtZoneEnv)
		assert.Equal(t, networkZone, dtZoneEnv.Value)

		preload := k8senv.Find(container.Env, PreloadEnv)
		require.NotNil(t, preload)
		assert.Contains(t, preload.Value, installPath)

		storageEnv := k8senv.Find(container.Env, DTStorageEnv)
		require.NotNil(t, storageEnv)
		assert.Contains(t, storageEnv.Value, DTStoragePath)

		runtimeClassEnv := k8senv.Find(container.Env, PodRuntimeClassEnv)
		assert.Nil(t, runtimeClassEnv)

		assert.True(t, containerIsInjected(*container, nil))
	})

	t.Run("add runtime class env when runtimeClassName is set", func(t *testing.T) {
		container := &corev1.Container{}
		dk := &dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				OneAgent: oneagent.Spec{ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{}},
			},
		}
		runtimeClassName := "gvisor"

		addOneAgentEnvsToContainer(dk, container, &corev1.Namespace{}, installPath, runtimeClassName)

		runtimeClassEnv := k8senv.Find(container.Env, PodRuntimeClassEnv)
		require.NotNil(t, runtimeClassEnv)
		assert.Equal(t, runtimeClassName, runtimeClassEnv.Value)
	})
}

func createTestMutationRequestWithoutInjectedContainers(t *testing.T) *dtwebhook.MutationRequest {
	t.Helper()

	return &dtwebhook.MutationRequest{
		Context: t.Context(),
		InstallContainer: &corev1.Container{
			Name: dtwebhook.InstallContainerName,
		},
		BaseRequest: &dtwebhook.BaseRequest{
			Pod: &corev1.Pod{
				TypeMeta:    metav1.TypeMeta{},
				Annotations: map[string]string{},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "sample-container-1",
							Image: "sample-image-1",
						},
						{
							Name:  "sample-container-2",
							Image: "sample-image-2",
						},
					},
				},
				Status: corev1.PodStatus{},
			},
			DynaKube: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{
						CodeModulesImage: "testimage",
					},
				}},
				Status: dynakube.DynaKubeStatus{
					CodeModules: oneagent.CodeModulesStatus{
						ImageID: "testimage",
					},
				},
			},
		},
	}
}

func createTestMutationRequestWithInjectedContainers(t *testing.T) *dtwebhook.MutationRequest {
	t.Helper()

	request := createTestMutationRequestWithoutInjectedContainers(t)

	i := 0
	addVolumeMounts(&request.Pod.Spec.Containers[i], "test", false)

	return request
}

func Test_setInjectedAnnotation(t *testing.T) {
	t.Run("should add annotation to nil map", func(t *testing.T) {
		mut := NewMutator()
		request := createTestMutationRequestWithInjectedContainers(t)

		require.False(t, mut.IsInjected(t.Context(), request.BaseRequest))
		setInjectedAnnotation(request.Pod)
		require.Len(t, request.Pod.Annotations, 1)
		require.True(t, mut.IsInjected(t.Context(), request.BaseRequest))
	})

	t.Run("should remove reason from map", func(t *testing.T) {
		mut := NewMutator()
		request := createTestMutationRequestWithInjectedContainers(t)
		setNotInjectedAnnotationFunc("test")(request.Pod)

		require.False(t, mut.IsInjected(t.Context(), request.BaseRequest))
		setInjectedAnnotation(request.Pod)
		require.Len(t, request.Pod.Annotations, 1)
		require.True(t, mut.IsInjected(t.Context(), request.BaseRequest))
	})
}

func Test_setNotInjectedAnnotationFunc(t *testing.T) {
	t.Run("should add annotations to nil map", func(t *testing.T) {
		mut := NewMutator()
		request := createTestMutationRequestWithoutInjectedContainers(t)

		require.False(t, mut.IsInjected(t.Context(), request.BaseRequest))
		setNotInjectedAnnotationFunc("test")(request.Pod)
		require.Len(t, request.Pod.Annotations, 2)
		require.False(t, mut.IsInjected(t.Context(), request.BaseRequest))
	})
}
