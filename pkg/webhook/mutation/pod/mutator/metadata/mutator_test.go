// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package metadata

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	containerattr "github.com/Dynatrace/dynatrace-bootstrapper/cmd/k8sinit/configure/attributes/container"
	"github.com/Dynatrace/dynatrace-operator/cmd/bootstrapper"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/metadataenrichment"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/installconfig"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sresource"
	"github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/attributes"
	dtwebhook "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator"
	oacommon "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestIsEnabled(t *testing.T) {
	matchLabels := map[string]string{
		"match": "me",
	}

	type testCase struct {
		title      string
		podMods    func(*corev1.Pod)
		nsMods     func(*corev1.Namespace)
		dkMods     func(*dynakube.DynaKube)
		withCSI    bool
		withoutCSI bool
	}

	cases := []testCase{
		{
			title:      "nothing enabled => not enabled",
			podMods:    func(p *corev1.Pod) {},
			nsMods:     func(n *corev1.Namespace) {},
			dkMods:     func(dk *dynakube.DynaKube) {},
			withCSI:    false,
			withoutCSI: false,
		},
		{
			title:   "meta enabled => enabled",
			podMods: func(p *corev1.Pod) {},
			nsMods:  func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.MetadataEnrichment.Enabled = new(true)
			},
			withCSI:    true,
			withoutCSI: true,
		},
		{
			title:   "meta enabled + auto-inject false => disabled",
			podMods: func(p *corev1.Pod) {},
			nsMods:  func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.MetadataEnrichment.Enabled = new(true)
				dk.Annotations = map[string]string{
					exp.InjectionAutomaticKey: "false",
				}
			},
			withCSI:    false,
			withoutCSI: false,
		},
		{
			title:   "meta enabled + auto-inject false + no pod annotation => disabled",
			podMods: func(p *corev1.Pod) {},
			nsMods:  func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.MetadataEnrichment.Enabled = new(true)
				dk.Annotations = map[string]string{
					exp.InjectionAutomaticKey: "false",
				}
			},
			withCSI:    false,
			withoutCSI: false,
		},
		{
			title: "meta enabled + auto-inject false + pod annotation => enabled",
			podMods: func(p *corev1.Pod) {
				p.Annotations = map[string]string{
					AnnotationInject: "true",
				}
			},
			nsMods: func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.MetadataEnrichment.Enabled = new(true)
				dk.Annotations = map[string]string{
					exp.InjectionAutomaticKey: "false",
				}
			},
			withCSI:    true,
			withoutCSI: true,
		},
		{
			title:   "meta enabled + labels not match => disabled",
			podMods: func(p *corev1.Pod) {},
			nsMods:  func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.MetadataEnrichment.Enabled = new(true)
				dk.Spec.MetadataEnrichment.NamespaceSelector = metav1.LabelSelector{
					MatchLabels: matchLabels,
				}
			},
			withCSI:    false,
			withoutCSI: false,
		},
		{
			title:   "meta enabled + labels match => enabled",
			podMods: func(p *corev1.Pod) {},
			nsMods: func(n *corev1.Namespace) {
				n.Labels = matchLabels
			},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.MetadataEnrichment.Enabled = new(true)
				dk.Spec.MetadataEnrichment.NamespaceSelector = metav1.LabelSelector{
					MatchLabels: matchLabels,
				}
			},
			withCSI:    true,
			withoutCSI: true,
		},
		{
			title:   "OA => disabled",
			podMods: func(p *corev1.Pod) {},
			nsMods:  func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
				dk.Spec.MetadataEnrichment.Enabled = new(false)
			},
			withCSI:    false,
			withoutCSI: false,
		},
		{
			title: "OA + ephemeral Volume-Type => disabled",
			podMods: func(p *corev1.Pod) {
				p.Annotations = map[string]string{oacommon.AnnotationVolumeType: oacommon.EphemeralVolumeType}
			},
			nsMods: func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
			},
			withCSI:    false,
			withoutCSI: false,
		},
		{
			title: "OA + csi Volume-Type => disabled",
			podMods: func(p *corev1.Pod) {
				p.Annotations = map[string]string{oacommon.AnnotationVolumeType: oacommon.CSIVolumeType}
			},
			nsMods: func(n *corev1.Namespace) {},
			dkMods: func(dk *dynakube.DynaKube) {
				dk.Spec.OneAgent.ApplicationMonitoring = &oneagent.ApplicationMonitoringSpec{}
				dk.Spec.MetadataEnrichment.Enabled = new(false)
			},
			withCSI:    false,
			withoutCSI: false,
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

			mut := NewMutator(fake.NewClient())

			req := &dtwebhook.MutationRequest{BaseRequest: &dtwebhook.BaseRequest{Pod: pod, DynaKube: dk, Namespace: ns}}

			assert.Equal(t, test.withCSI, mut.IsEnabled(t.Context(), req.BaseRequest))

			installconfig.SetModulesOverride(t, installconfig.Modules{CSIDriver: false})

			assert.Equal(t, test.withoutCSI, mut.IsEnabled(t.Context(), req.BaseRequest))
		})
	}
}

func Test_setInjectedAnnotation(t *testing.T) {
	t.Run("should add annotation to nil map", func(t *testing.T) {
		mut := NewMutator(nil)
		request := createTestMutationRequest(t, nil, nil)

		require.False(t, mut.IsInjected(t.Context(), request.BaseRequest))
		setInjectedAnnotation(request.Pod)
		require.Len(t, request.Pod.Annotations, 1)
		require.True(t, mut.IsInjected(t.Context(), request.BaseRequest))
	})

	t.Run("should remove reason from map", func(t *testing.T) {
		mut := NewMutator(nil)
		request := createTestMutationRequest(t, nil, nil)
		setNotInjectedAnnotationFunc("test")(request.Pod)

		require.False(t, mut.IsInjected(t.Context(), request.BaseRequest))
		setInjectedAnnotation(request.Pod)
		require.Len(t, request.Pod.Annotations, 1)
		require.True(t, mut.IsInjected(t.Context(), request.BaseRequest))
	})
}

func Test_setNotInjectedAnnotationFunc(t *testing.T) {
	t.Run("should add annotations to nil map", func(t *testing.T) {
		mut := NewMutator(nil)
		request := createTestMutationRequest(t, nil, nil)

		require.False(t, mut.IsInjected(t.Context(), request.BaseRequest))
		setNotInjectedAnnotationFunc("test")(request.Pod)
		require.Len(t, request.Pod.Annotations, 2)
		require.False(t, mut.IsInjected(t.Context(), request.BaseRequest))
	})
}

func TestMutate(t *testing.T) {
	pod := corev1.Pod{
		Namespace: "test",
		OwnerReferences: []metav1.OwnerReference{
			{
				Name:       "owner",
				APIVersion: "v1",
				Kind:       "ReplicationController",
				Controller: new(true),
			},
		},
	}

	t.Run("metadata enrichment fails => error", func(t *testing.T) {
		request := &dtwebhook.MutationRequest{
			Context: t.Context(),
			BaseRequest: &dtwebhook.BaseRequest{
				Namespace: &corev1.Namespace{},
				Pod:       pod.DeepCopy(),
				DynaKube: &dynakube.DynaKube{
					Spec: dynakube.DynaKubeSpec{
						MetadataEnrichment: metadataenrichment.Spec{
							Enabled: new(true),
						},
					},
				},
			},
			InstallContainer: &corev1.Container{},
		}
		mut := NewMutator(fake.NewClient())

		err := mut.Mutate(request)
		require.Error(t, err)
	})
	t.Run("metadata enrichment passes => additional args and annotations", func(t *testing.T) {
		const (
			nsMetaAnnotationKey          = "meta-annotation-key"
			nsMetaAnnotationValue        = "meta-annotation-value"
			testSecContextLabel          = "test-security-context-label"
			testCostCenterAnnotation     = "test-cost-center-annotation"
			testCustomMetadataLabel      = "test-custom-metadata-label"
			testCustomMetadataAnnotation = "test-custom-metadata-annotation"
			testKubeSystemID             = "01234567-abcd-efgh-ijkl-987654321zyx"
			testClusterName              = "dynakube"
			testClusterMEID              = "KUBERNETES_CLUSTER-DE4AF78E24729521"
		)

		type testCase struct {
			name                      string
			annotations               map[string]string
			withDeprecatedAnnotations bool
		}

		testCases := []testCase{
			{
				name:                      "without deprecated annotations",
				annotations:               map[string]string{exp.EnrichmentEnableAttributesDTKubernetes: "false"},
				withDeprecatedAnnotations: false,
			},
			{
				name:                      "with deprecated annotations",
				annotations:               map[string]string{},
				withDeprecatedAnnotations: true,
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				initContainer := &corev1.Container{
					Args: []string{},
				}
				pod := pod.DeepCopy()

				owner := &corev1.ReplicationController{
					APIVersion: "v1",
					Kind:       "ReplicationController",
					Name:       "owner",
					Namespace:  pod.Namespace,
				}

				expectedPod := pod.DeepCopy()

				request := &dtwebhook.MutationRequest{
					Context: t.Context(),
					BaseRequest: &dtwebhook.BaseRequest{
						Pod: pod,
						DynaKube: &dynakube.DynaKube{
							Annotations: tc.annotations,
							Spec: dynakube.DynaKubeSpec{
								MetadataEnrichment: metadataenrichment.Spec{
									Enabled: new(true),
								},
							},
							Status: dynakube.DynaKubeStatus{
								KubeSystemUUID:        testKubeSystemID,
								KubernetesClusterMEID: testClusterMEID,
								KubernetesClusterName: testClusterName,
								MetadataEnrichment: metadataenrichment.Status{
									Rules: []metadataenrichment.Rule{
										{
											Type:   "LABEL",
											Source: testSecContextLabel,
											Target: "dt.security_context",
										},
										{
											Type:   "LABEL",
											Source: testCustomMetadataLabel,
										},
										{
											Type:   "ANNOTATION",
											Source: testCostCenterAnnotation,
											Target: "dt.cost.costcenter",
										},
										{
											Type:   "ANNOTATION",
											Source: testCustomMetadataAnnotation,
										},
									},
								},
							},
						},
						Namespace: &corev1.Namespace{
							Name: pod.Namespace,
							Annotations: map[string]string{
								metadataenrichment.Prefix + nsMetaAnnotationKey: nsMetaAnnotationValue,
								testCostCenterAnnotation:                        "cost-center",
								testCustomMetadataAnnotation:                    "custom-meta-annotation",
							},
							Labels: map[string]string{
								testSecContextLabel:     "high",
								testCustomMetadataLabel: "custom-meta-label",
							},
						},
					},
					InstallContainer: initContainer,
				}

				mut := NewMutator(fake.NewClient(owner, pod))

				err := mut.Mutate(request)
				require.NoError(t, err)
				require.NotEqual(t, *expectedPod, *request.Pod)
				require.NotEmpty(t, request.Pod.OwnerReferences)

				assert.Contains(t, request.InstallContainer.Args, attributes.ToArg("k8s.workload.kind", strings.ToLower(request.Pod.OwnerReferences[0].Kind)))
				assert.Contains(t, request.InstallContainer.Args, attributes.ToArg("k8s.workload.name", request.Pod.OwnerReferences[0].Name))
				assert.Contains(t, request.InstallContainer.Args, attributes.ToArg(nsMetaAnnotationKey, nsMetaAnnotationValue))

				if tc.withDeprecatedAnnotations {
					assert.Contains(t, request.InstallContainer.Args, attributes.ToArg(attributes.DeprecatedWorkloadKindKey, strings.ToLower(request.Pod.OwnerReferences[0].Kind)))
					assert.Contains(t, request.InstallContainer.Args, attributes.ToArg(attributes.DeprecatedWorkloadNameKey, request.Pod.OwnerReferences[0].Name))
				} else {
					assert.NotContains(t, request.InstallContainer.Args, attributes.ToArg(attributes.DeprecatedWorkloadKindKey, strings.ToLower(request.Pod.OwnerReferences[0].Kind)))
					assert.NotContains(t, request.InstallContainer.Args, attributes.ToArg(attributes.DeprecatedWorkloadNameKey, request.Pod.OwnerReferences[0].Name))
				}

				assert.Contains(t, request.InstallContainer.Args, attributes.ToArg("dt.security_context", "high"))
				assert.Contains(t, request.InstallContainer.Args, attributes.ToArg("dt.cost.costcenter", "cost-center"))
				assert.Contains(t, request.InstallContainer.Args, attributes.ToArg("k8s.namespace.label."+testCustomMetadataLabel, "custom-meta-label"))
				assert.Contains(t, request.InstallContainer.Args, attributes.ToArg("k8s.namespace.annotation."+testCustomMetadataAnnotation, "custom-meta-annotation"))
				assert.Contains(t, request.InstallContainer.Args, "--"+bootstrapper.MetadataEnrichmentFlag)

				// annotations are written by the post-step in webhook.Handle, not by Mutate directly
				require.NotNil(t, request.AnnotationWriter)
				require.NoError(t, request.AnnotationWriter.ApplyJSONAnnotationToPod(request.Pod))

				// only the injected annotation and the JSON block are written
				require.Len(t, request.Pod.Annotations, 2)
				assert.Equal(t, "true", request.Pod.Annotations[AnnotationInjected])
				jsonAnnotationVal := request.Pod.Annotations[metadataenrichment.Annotation]
				require.NotEmpty(t, jsonAnnotationVal)
				var jsonAttrs map[string]string
				require.NoError(t, json.Unmarshal([]byte(jsonAnnotationVal), &jsonAttrs))
				assert.Equal(t, strings.ToLower(request.Pod.OwnerReferences[0].Kind), jsonAttrs[attributes.K8sWorkloadKindAttr])
				assert.Equal(t, request.Pod.OwnerReferences[0].Name, jsonAttrs[attributes.K8sWorkloadNameAttr])
				assert.Equal(t, nsMetaAnnotationValue, jsonAttrs[nsMetaAnnotationKey])
			})
		}
	})
}

func TestMutate_ResourceAttributes(t *testing.T) {
	const (
		podNamespace    = "test-ns"
		globalKey       = "global-key"
		globalValue     = "global-value"
		additionalKey   = "additional-key"
		additionalValue = "additional-value"
		collisionKey    = "collision-key"
		globalCollVal   = "global-collision-value"
		addCollVal      = "additional-collision-value"
	)

	type testCase struct {
		name        string
		dkSpec      dynakube.DynaKubeSpec
		wantArgs    []string
		notWantArgs []string
	}

	cases := []testCase{
		{
			name: "OA enabled, no resource attributes set",
			dkSpec: dynakube.DynaKubeSpec{
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{},
				},
				MetadataEnrichment: metadataenrichment.Spec{Enabled: new(true)},
			},
			notWantArgs: []string{
				attributes.ToArg(globalKey, globalValue),
				attributes.ToArg(additionalKey, additionalValue),
			},
		},
		{
			name: "OA enabled (ApplicationMonitoring), only global resource attributes",
			dkSpec: dynakube.DynaKubeSpec{
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{},
				},
				MetadataEnrichment: metadataenrichment.Spec{Enabled: new(true)},
				ResourceAttributes: map[string]string{globalKey: globalValue},
			},
			wantArgs: []string{attributes.ToArg(globalKey, globalValue)},
		},
		{
			name: "OA enabled (ApplicationMonitoring), only additionalResourceAttributes",
			dkSpec: dynakube.DynaKubeSpec{
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{
						AdditionalResourceAttributes: map[string]string{additionalKey: additionalValue},
					},
				},
				MetadataEnrichment: metadataenrichment.Spec{Enabled: new(true)},
			},
			wantArgs: []string{attributes.ToArg(additionalKey, additionalValue)},
		},
		{
			name: "OA enabled (CloudNativeFullStack), only additionalResourceAttributes",
			dkSpec: dynakube.DynaKubeSpec{
				OneAgent: oneagent.Spec{
					CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{
						AdditionalResourceAttributes: map[string]string{additionalKey: additionalValue},
					},
				},
				MetadataEnrichment: metadataenrichment.Spec{Enabled: new(true)},
			},
			wantArgs: []string{attributes.ToArg(additionalKey, additionalValue)},
		},
		{
			name: "OA enabled, both set, key collision - additional wins",
			dkSpec: dynakube.DynaKubeSpec{
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{
						AdditionalResourceAttributes: map[string]string{collisionKey: addCollVal},
					},
				},
				MetadataEnrichment: metadataenrichment.Spec{Enabled: new(true)},
				ResourceAttributes: map[string]string{collisionKey: globalCollVal},
			},
			wantArgs:    []string{attributes.ToArg(collisionKey, addCollVal)},
			notWantArgs: []string{attributes.ToArg(collisionKey, globalCollVal)},
		},
		{
			name: "OA enabled, user key collides with operator semantic key - user wins",
			dkSpec: dynakube.DynaKubeSpec{
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{},
				},
				MetadataEnrichment: metadataenrichment.Spec{Enabled: new(true)},
				ResourceAttributes: map[string]string{"k8s.namespace.name": "user-override"},
			},
			wantArgs:    []string{attributes.ToArg("k8s.namespace.name", "user-override")},
			notWantArgs: []string{attributes.ToArg("k8s.namespace.name", podNamespace)},
		},
		{
			name: "OA disabled, metadata enrichment only, global resource attributes applied",
			dkSpec: dynakube.DynaKubeSpec{
				MetadataEnrichment: metadataenrichment.Spec{Enabled: new(true)},
				ResourceAttributes: map[string]string{globalKey: globalValue},
			},
			wantArgs: []string{attributes.ToArg(globalKey, globalValue)},
		},
		{
			name: "OA disabled (HostMonitoring), additionalResourceAttributes ignored",
			dkSpec: dynakube.DynaKubeSpec{
				OneAgent: oneagent.Spec{
					HostMonitoring: &oneagent.HostInjectSpec{
						AdditionalResourceAttributes: map[string]string{additionalKey: additionalValue},
					},
				},
				MetadataEnrichment: metadataenrichment.Spec{Enabled: new(true)},
			},
			notWantArgs: []string{attributes.ToArg(additionalKey, additionalValue)},
		},
		{
			name: "empty key and empty value are filtered out",
			dkSpec: dynakube.DynaKubeSpec{
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{},
				},
				MetadataEnrichment: metadataenrichment.Spec{Enabled: new(true)},
				ResourceAttributes: map[string]string{
					"":          "empty-key-value",
					"empty-val": "",
					globalKey:   globalValue,
				},
			},
			wantArgs:    []string{attributes.ToArg(globalKey, globalValue)},
			notWantArgs: []string{attributes.ToArg("empty-val", "")},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pod := &corev1.Pod{
				Kind:       "Pod",
				APIVersion: "v1",
				Name:       "test-pod",
				Namespace:  podNamespace,
			}

			request := &dtwebhook.MutationRequest{
				Context: t.Context(),
				BaseRequest: &dtwebhook.BaseRequest{
					Pod:      pod,
					DynaKube: &dynakube.DynaKube{Spec: tc.dkSpec},
					Namespace: &corev1.Namespace{
						Name: podNamespace,
					},
				},
				InstallContainer: &corev1.Container{Args: []string{}},
			}

			mut := NewMutator(fake.NewClient())
			err := mut.Mutate(request)
			require.NoError(t, err)

			for _, want := range tc.wantArgs {
				assert.Contains(t, request.InstallContainer.Args, want)
			}
			for _, notWant := range tc.notWantArgs {
				assert.NotContains(t, request.InstallContainer.Args, notWant)
			}
		})
	}
}

func TestMutateInjectPullSecretReferenceFF(t *testing.T) {
	pod := corev1.Pod{
		Namespace: "test",
		OwnerReferences: []metav1.OwnerReference{
			{
				Name:       "owner",
				APIVersion: "v1",
				Kind:       "ReplicationController",
				Controller: new(true),
			},
		},
	}

	owner := &corev1.ReplicationController{
		APIVersion: "v1",
		Kind:       "ReplicationController",
		Name:       "owner",
		Namespace:  pod.Namespace,
	}

	createTestMutationRequest := func(t *testing.T) *dtwebhook.MutationRequest {
		return &dtwebhook.MutationRequest{
			Context: t.Context(),
			BaseRequest: &dtwebhook.BaseRequest{
				Namespace: &corev1.Namespace{
					Name: pod.Namespace,
				},
				Pod: pod.DeepCopy(),
				DynaKube: &dynakube.DynaKube{
					Spec: dynakube.DynaKubeSpec{},
				},
			},
			InstallContainer: &corev1.Container{},
		}
	}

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
			request := createTestMutationRequest(t)
			request.DynaKube.Annotations = tc.annotations
			request.DynaKube.Spec.CustomPullSecret = tc.customPullSecret
			if tc.helmEnv != "" {
				t.Setenv(k8senv.DTOperatorPullSecretEnvName, tc.helmEnv)
			}
			request.Pod.Spec.ImagePullSecrets = tc.podRefs

			mut := NewMutator(fake.NewClient(owner, pod.DeepCopy()))
			err := mut.Mutate(request)
			require.NoError(t, err)

			assertPullSecrets(t, request.Pod.Spec.ImagePullSecrets, tc.refs...)
		})
	}
}

func createTestMutationRequest(t *testing.T, dk *dynakube.DynaKube, annotations map[string]string) *dtwebhook.MutationRequest {
	t.Helper()

	if dk == nil {
		dk = &dynakube.DynaKube{}
	}

	return dtwebhook.NewMutationRequest(
		t.Context(),
		getTestNamespace(dk),
		&corev1.Container{
			Name: dtwebhook.InstallContainerName,
		},
		getTestPod(annotations),
		dk,
	)
}

func getTestNamespace(dk *dynakube.DynaKube) *corev1.Namespace {
	return &corev1.Namespace{
		Name: "test-ns",
		Labels: map[string]string{
			dtwebhook.InjectionInstanceLabel: dk.Name,
		},
	}
}

func getTestPod(annotations map[string]string) *corev1.Pod {
	return &corev1.Pod{
		Name:        "test-pod",
		Namespace:   "test-ns",
		Annotations: annotations,
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{
					Name:  "container-1",
					Image: "alpine-1",
					VolumeMounts: []corev1.VolumeMount{
						{
							Name:      "volume",
							MountPath: "/volume",
						},
					},
				},
				{
					Name:  "container-2",
					Image: "alpine-2",
					VolumeMounts: []corev1.VolumeMount{
						{
							Name:      "volume",
							MountPath: "/volume",
						},
					},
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
}

func TestAddContainerAttributes(t *testing.T) {
	// request to pre-mount required volumes: OneAgent or Enrichment or both
	vmBaseRequest := &dtwebhook.BaseRequest{
		Pod: &corev1.Pod{
			Annotations: map[string]string{
				dtwebhook.AnnotationInjectionSplitMounts: "false",
			},
		},
		DynaKube: &dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				MetadataEnrichment: metadataenrichment.Spec{
					Enabled: new(true),
				},
				OneAgent: oneagent.Spec{
					ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{},
				},
			},
		},
	}

	validateContainerAttributes := func(t *testing.T, pod *corev1.Pod, args []string) {
		t.Helper()

		require.NotEmpty(t, args)

		for _, arg := range args {
			splitArg := strings.Split(arg, "=")
			require.Len(t, splitArg, 2)

			var attr containerattr.Attributes

			require.NoError(t, json.Unmarshal([]byte(splitArg[1]), &attr))
			assert.Contains(t, pod.Spec.Containers, corev1.Container{
				Name:  attr.ContainerName,
				Image: attr.ToURI(),
				VolumeMounts: []corev1.VolumeMount{
					{
						Name:      volumes.ConfigVolumeName,
						MountPath: volumes.ConfigMountPath,
						SubPath:   attr.ContainerName,
					},
				},
			})
		}
	}

	t.Run("add container-attributes + mount", func(t *testing.T) {
		app1Container := corev1.Container{
			Name:  "app-1-name",
			Image: "registry1.example.com/repository/image:tag",
		}
		app2Container := corev1.Container{
			Name:  "app-2-name",
			Image: "registry2.example.com/repository/image:tag",
		}
		initContainer := &corev1.Container{
			Args: []string{},
		}
		pod := &corev1.Pod{
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					app1Container,
					app2Container,
				},
			},
		}

		request := dtwebhook.MutationRequest{
			BaseRequest: &dtwebhook.BaseRequest{
				DynaKube: &dynakube.DynaKube{},
				Pod:      pod,
			},
			InstallContainer: initContainer,
		}

		mutated, err := AddContainerAttributes(request.BaseRequest, initContainer)
		require.NoError(t, err)
		assert.True(t, mutated)

		validateContainerAttributes(t, pod, initContainer.Args)
	})

	t.Run("no new container ==> no new arg", func(t *testing.T) {
		app1Container := &corev1.Container{
			Name:  "app-1-name",
			Image: "registry1.example.com/repository/image:tag",
		}
		volumes.AddConfigVolumeMount(app1Container, vmBaseRequest)

		app2Container := &corev1.Container{
			Name:  "app-2-name",
			Image: "registry2.example.com/repository/image:tag",
		}
		volumes.AddConfigVolumeMount(app2Container, vmBaseRequest)

		initContainer := &corev1.Container{
			Args: []string{},
		}
		pod := &corev1.Pod{
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					*app1Container,
					*app2Container,
				},
			},
		}

		request := dtwebhook.MutationRequest{
			BaseRequest: &dtwebhook.BaseRequest{
				DynaKube: &dynakube.DynaKube{},
				Pod:      pod,
			},
			InstallContainer: initContainer,
		}

		mutated, err := AddContainerAttributes(request.BaseRequest, initContainer)

		require.NoError(t, err)
		assert.False(t, mutated)

		require.Empty(t, initContainer.Args)
	})

	t.Run("partially new => only add new", func(t *testing.T) {
		app1Container := &corev1.Container{
			Name:  "app-1-name",
			Image: "registry1.example.com/repository/image:tag",
		}
		volumes.AddConfigVolumeMount(app1Container, vmBaseRequest)

		app2Container := corev1.Container{
			Name:  "app-2-name",
			Image: "registry2.example.com/repository/image:tag",
		}

		initContainer := &corev1.Container{
			Args: []string{},
		}
		pod := &corev1.Pod{
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					*app1Container,
					app2Container,
				},
			},
		}

		request := dtwebhook.MutationRequest{
			BaseRequest: &dtwebhook.BaseRequest{
				DynaKube: &dynakube.DynaKube{},
				Pod:      pod,
			},
			InstallContainer: initContainer,
		}

		mutated, err := AddContainerAttributes(request.BaseRequest, initContainer)

		require.NoError(t, err)
		assert.True(t, mutated)

		require.Len(t, initContainer.Args, 1)
		validateContainerAttributes(t, pod, initContainer.Args)
	})
}

func TestAddContainerAttributesWithSplitVolumes(t *testing.T) {
	// request to pre-mount required volumes: OneAgent or Enrichment or both
	vmBaseRequest := func(metadataEnrichment bool, oneAgent bool) *dtwebhook.BaseRequest {
		br := &dtwebhook.BaseRequest{
			Pod: &corev1.Pod{
				Annotations: map[string]string{
					dtwebhook.AnnotationInjectionSplitMounts: "true",
				},
			},
			DynaKube: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					MetadataEnrichment: metadataenrichment.Spec{
						Enabled: new(metadataEnrichment),
					},
				},
			},
		}
		if oneAgent {
			br.DynaKube.Spec.OneAgent = oneagent.Spec{
				ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{},
			}
		}

		return br
	}

	validateContainerAttributes := func(t *testing.T, pod *corev1.Pod, args []string) {
		t.Helper()

		require.NotEmpty(t, args)

		for i := range pod.Spec.Containers {
			slices.SortFunc(pod.Spec.Containers[i].VolumeMounts, func(a, b corev1.VolumeMount) int {
				return strings.Compare(a.MountPath, b.MountPath)
			})
		}

		for _, arg := range args {
			splitArg := strings.Split(arg, "=")
			require.Len(t, splitArg, 2)

			var attr containerattr.Attributes

			require.NoError(t, json.Unmarshal([]byte(splitArg[1]), &attr))

			assert.Contains(t, pod.Spec.Containers, corev1.Container{
				Name:  attr.ContainerName,
				Image: attr.ToURI(),
				VolumeMounts: []corev1.VolumeMount{
					{
						Name:      volumes.ConfigVolumeName,
						MountPath: filepath.Join(volumes.ConfigMountPath, "enrichment", "dt_metadata.json"),
						SubPath:   filepath.Join(attr.ContainerName, "enrichment", "dt_metadata.json"),
					},
					{
						Name:      volumes.ConfigVolumeName,
						MountPath: filepath.Join(volumes.ConfigMountPath, "enrichment", "dt_metadata.properties"),
						SubPath:   filepath.Join(attr.ContainerName, "enrichment", "dt_metadata.properties"),
					},
					{
						Name:      volumes.ConfigVolumeName,
						MountPath: filepath.Join(volumes.ConfigMountPath, "enrichment", "endpoint"),
						SubPath:   filepath.Join(attr.ContainerName, "enrichment", "endpoint"),
					},
					{
						Name:      volumes.ConfigVolumeName,
						MountPath: filepath.Join(volumes.ConfigMountPath, "oneagent"),
						SubPath:   filepath.Join(attr.ContainerName, "oneagent"),
					},
				},
			})
		}
	}

	validateContainerAttributesforMetadataEnrichment := func(t *testing.T, pod *corev1.Pod, args []string) {
		t.Helper()

		require.NotEmpty(t, args)

		for _, arg := range args {
			splitArg := strings.Split(arg, "=")
			require.Len(t, splitArg, 2)

			var attr containerattr.Attributes

			require.NoError(t, json.Unmarshal([]byte(splitArg[1]), &attr))

			assert.Contains(t, pod.Spec.Containers, corev1.Container{
				Name:  attr.ContainerName,
				Image: attr.ToURI(),
				VolumeMounts: []corev1.VolumeMount{
					{
						Name:      volumes.ConfigVolumeName,
						MountPath: filepath.Join(volumes.ConfigMountPath, "enrichment", "dt_metadata.json"),
						SubPath:   filepath.Join(attr.ContainerName, "enrichment", "dt_metadata.json"),
					},
					{
						Name:      volumes.ConfigVolumeName,
						MountPath: filepath.Join(volumes.ConfigMountPath, "enrichment", "dt_metadata.properties"),
						SubPath:   filepath.Join(attr.ContainerName, "enrichment", "dt_metadata.properties"),
					},
					{
						Name:      volumes.ConfigVolumeName,
						MountPath: filepath.Join(volumes.ConfigMountPath, "enrichment", "endpoint"),
						SubPath:   filepath.Join(attr.ContainerName, "enrichment", "endpoint"),
					},
				},
			})
		}
	}

	t.Run("add container-attributes + mount", func(t *testing.T) {
		app1Container := corev1.Container{
			Name:  "app-1-name",
			Image: "registry1.example.com/repository/image:tag",
		}
		app2Container := corev1.Container{
			Name:  "app-2-name",
			Image: "registry2.example.com/repository/image:tag",
		}
		initContainer := &corev1.Container{
			Args: []string{},
		}
		pod := &corev1.Pod{
			Annotations: map[string]string{
				dtwebhook.AnnotationInjectionSplitMounts: "true",
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					app1Container,
					app2Container,
				},
			},
		}

		request := dtwebhook.MutationRequest{
			BaseRequest: &dtwebhook.BaseRequest{
				Pod: pod,
				DynaKube: &dynakube.DynaKube{
					Spec: dynakube.DynaKubeSpec{
						MetadataEnrichment: metadataenrichment.Spec{
							Enabled: new(true),
						},
						OneAgent: oneagent.Spec{
							ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{},
						},
					},
				},
			},
			InstallContainer: initContainer,
		}

		mutated, err := AddContainerAttributes(request.BaseRequest, initContainer)

		require.NoError(t, err)
		assert.True(t, mutated)

		validateContainerAttributes(t, pod, initContainer.Args)
	})

	t.Run("no new container ==> no new arg", func(t *testing.T) {
		app1Container := &corev1.Container{
			Name:  "app-1-name",
			Image: "registry1.example.com/repository/image:tag",
		}
		volumes.AddConfigVolumeMount(app1Container, vmBaseRequest(true, true))

		app2Container := &corev1.Container{
			Name:  "app-2-name",
			Image: "registry2.example.com/repository/image:tag",
		}
		volumes.AddConfigVolumeMount(app2Container, vmBaseRequest(true, true))

		initContainer := &corev1.Container{
			Args: []string{},
		}
		pod := &corev1.Pod{
			Annotations: map[string]string{
				dtwebhook.AnnotationInjectionSplitMounts: "true",
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					*app1Container,
					*app2Container,
				},
			},
		}

		request := dtwebhook.MutationRequest{
			BaseRequest: &dtwebhook.BaseRequest{
				Pod: pod,
				DynaKube: &dynakube.DynaKube{
					Spec: dynakube.DynaKubeSpec{
						MetadataEnrichment: metadataenrichment.Spec{
							Enabled: new(true),
						},
						OneAgent: oneagent.Spec{
							ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{},
						},
					},
				},
			},
			InstallContainer: initContainer,
		}

		mutated, err := AddContainerAttributes(request.BaseRequest, initContainer)

		require.NoError(t, err)
		assert.False(t, mutated)

		require.Empty(t, initContainer.Args)
	})

	t.Run("partially new => only add new", func(t *testing.T) {
		app1Container := &corev1.Container{
			Name:  "app-1-name",
			Image: "registry1.example.com/repository/image:tag",
		}
		volumes.AddConfigVolumeMount(app1Container, vmBaseRequest(true, true))

		app2Container := corev1.Container{
			Name:  "app-2-name",
			Image: "registry2.example.com/repository/image:tag",
		}

		initContainer := &corev1.Container{
			Args: []string{},
		}
		pod := &corev1.Pod{
			Annotations: map[string]string{
				dtwebhook.AnnotationInjectionSplitMounts: "true",
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					*app1Container,
					app2Container,
				},
			},
		}

		request := dtwebhook.MutationRequest{
			BaseRequest: &dtwebhook.BaseRequest{
				Pod: pod,
				DynaKube: &dynakube.DynaKube{
					Spec: dynakube.DynaKubeSpec{
						MetadataEnrichment: metadataenrichment.Spec{
							Enabled: new(true),
						},
						OneAgent: oneagent.Spec{
							ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{},
						},
					},
				},
			},
			InstallContainer: initContainer,
		}

		mutated, err := AddContainerAttributes(request.BaseRequest, initContainer)

		require.NoError(t, err)
		assert.True(t, mutated)

		require.Len(t, initContainer.Args, 1)
		validateContainerAttributes(t, pod, initContainer.Args)
	})

	t.Run("partially new => add oneagent or enrichment", func(t *testing.T) {
		app1Container := corev1.Container{
			Name:  "app-1-name",
			Image: "registry1.example.com/repository/image:tag",
			VolumeMounts: []corev1.VolumeMount{
				{
					Name:      volumes.ConfigVolumeName,
					MountPath: filepath.Join(volumes.ConfigMountPath, "oneagent"),
					SubPath:   filepath.Join("app-1-name", "oneagent"),
				},
			},
		}

		app2Container := &corev1.Container{
			Name:  "app-2-name",
			Image: "registry2.example.com/repository/image:tag",
		}
		volumes.AddConfigVolumeMount(app2Container, vmBaseRequest(true, false))

		initContainer := &corev1.Container{
			Args: []string{},
		}
		pod := &corev1.Pod{
			Annotations: map[string]string{
				dtwebhook.AnnotationInjectionSplitMounts: "true",
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					app1Container,
					*app2Container,
				},
			},
		}

		request := dtwebhook.MutationRequest{
			BaseRequest: &dtwebhook.BaseRequest{
				Pod: pod,
				DynaKube: &dynakube.DynaKube{
					Spec: dynakube.DynaKubeSpec{
						MetadataEnrichment: metadataenrichment.Spec{
							Enabled: new(true),
						},
						OneAgent: oneagent.Spec{
							ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{},
						},
					},
				},
			},
			InstallContainer: initContainer,
		}

		mutated, err := AddContainerAttributes(request.BaseRequest, initContainer)

		require.NoError(t, err)
		assert.True(t, mutated)

		require.Len(t, initContainer.Args, 2)
		validateContainerAttributes(t, pod, initContainer.Args)
	})

	t.Run("partially new => add oneagent", func(t *testing.T) {
		app1Container := corev1.Container{
			Name:  "app-1-name",
			Image: "registry1.example.com/repository/image:tag",
		}

		app2Container := corev1.Container{
			Name:  "app-2-name",
			Image: "registry2.example.com/repository/image:tag",
		}

		initContainer := &corev1.Container{
			Args: []string{},
		}
		pod := &corev1.Pod{
			Annotations: map[string]string{
				dtwebhook.AnnotationInjectionSplitMounts: "true",
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					app1Container,
					app2Container,
				},
			},
		}

		request := dtwebhook.MutationRequest{
			BaseRequest: &dtwebhook.BaseRequest{
				Pod: pod,
				DynaKube: &dynakube.DynaKube{
					Spec: dynakube.DynaKubeSpec{
						MetadataEnrichment: metadataenrichment.Spec{
							Enabled: new(false),
						},
						OneAgent: oneagent.Spec{
							ApplicationMonitoring: &oneagent.ApplicationMonitoringSpec{},
						},
					},
				},
			},
			InstallContainer: initContainer,
		}

		mutated, err := AddContainerAttributes(request.BaseRequest, initContainer)

		require.NoError(t, err)
		assert.True(t, mutated)

		require.Len(t, initContainer.Args, 2)
		validateContainerAttributes(t, pod, initContainer.Args)
	})

	t.Run("partially new => add enrichment", func(t *testing.T) {
		app1Container := corev1.Container{
			Name:  "app-1-name",
			Image: "registry1.example.com/repository/image:tag",
		}

		app2Container := corev1.Container{
			Name:  "app-2-name",
			Image: "registry2.example.com/repository/image:tag",
		}

		initContainer := &corev1.Container{
			Args: []string{},
		}
		pod := &corev1.Pod{
			Annotations: map[string]string{
				dtwebhook.AnnotationInjectionSplitMounts: "true",
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					app1Container,
					app2Container,
				},
			},
		}

		request := dtwebhook.MutationRequest{
			BaseRequest: &dtwebhook.BaseRequest{
				Pod: pod,
				DynaKube: &dynakube.DynaKube{
					Spec: dynakube.DynaKubeSpec{
						MetadataEnrichment: metadataenrichment.Spec{
							Enabled: new(true),
						},
					},
				},
			},
			InstallContainer: initContainer,
		}

		mutated, err := AddContainerAttributes(request.BaseRequest, initContainer)

		require.NoError(t, err)
		assert.True(t, mutated)

		require.Len(t, initContainer.Args, 2)
		validateContainerAttributesforMetadataEnrichment(t, pod, initContainer.Args)
	})
}

func TestInitResources(t *testing.T) {
	t.Run("uses custom resources when initResources is set", func(t *testing.T) {
		customResources := &corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("50m"),
				corev1.ResourceMemory: resource.MustParse("64Mi"),
			},
			Limits: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("200m"),
				corev1.ResourceMemory: resource.MustParse("128Mi"),
			},
		}

		dk := &dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				MetadataEnrichment: metadataenrichment.Spec{InitResources: customResources},
			},
		}

		assert.Equal(t, *customResources, initResources(dk))
	})

	t.Run("falls back to defaults when initResources is not set", func(t *testing.T) {
		dk := &dynakube.DynaKube{}

		expected := corev1.ResourceRequirements{
			Requests: k8sresource.NewResourceList("30m", "30Mi"),
			Limits:   k8sresource.NewResourceList("100m", "60Mi"),
		}
		assert.Equal(t, expected, initResources(dk))
	})
}
