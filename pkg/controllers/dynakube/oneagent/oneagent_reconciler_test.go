// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package oneagent

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/activegate"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme/fake"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/types"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace"
	oaclient "github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/connectioninfo"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/deploymentmetadata"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/oneagent/daemonset"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/token"
	"github.com/Dynatrace/dynatrace-operator/pkg/injection/namespace/bootstrapperconfig"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/hasher"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sconditions"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8slabel"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8sconfigmap"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8sdaemonset"
	"github.com/Dynatrace/dynatrace-operator/pkg/version"
	"github.com/pkg/errors"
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
	testClusterID = "test-cluster-id"
)

var anyCtx = mock.MatchedBy(func(context.Context) bool { return true })

func TestReconcile(t *testing.T) {
	ctx := t.Context()
	namespace := "dynatrace"
	dkName := "dynakube"

	t.Run("create DaemonSet in case OneAgent is needed", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name: dkName, Namespace: namespace,
			Spec: dynakube.DynaKubeSpec{
				OneAgent: oneagent.Spec{
					CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
				},
			},
		}
		dk.Status.OneAgent.ConnectionInfo.TenantUUID = "test-tenant"
		fakeClient := fake.NewClient(dk)

		reconciler := &Reconciler{
			client:                   fakeClient,
			apiReader:                fakeClient,
			configmap:                k8sconfigmap.Query(fakeClient, fakeClient),
			daemonset:                k8sdaemonset.Query(fakeClient, fakeClient),
			versionReconciler:        createVersionReconcilerMock(t),
			connectionInfoReconciler: createConnectionInfoReconcilerMock(t),
		}

		err := reconciler.Reconcile(ctx, dk, &dynatrace.Client{}, createTokens())
		require.NoError(t, err)

		dsActual := &appsv1.DaemonSet{}
		err = fakeClient.Get(ctx, client.ObjectKey{Name: dk.OneAgent().GetDaemonsetName(), Namespace: namespace}, dsActual)
		require.NoError(t, err, "failed to get DaemonSet")
		assert.Equal(t, namespace, dsActual.Namespace, "wrong namespace")
		assert.Equal(t, dk.OneAgent().GetDaemonsetName(), dsActual.GetObjectMeta().GetName(), "wrong name")

		assert.NotNil(t, dsActual.Spec.Template.Spec.Affinity)
	})

	t.Run("stale error condition is cleared even if DaemonSet is unchanged", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name: dkName, Namespace: namespace,
			Spec: dynakube.DynaKubeSpec{
				OneAgent: oneagent.Spec{
					CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
				},
			},
		}
		dk.Status.OneAgent.ConnectionInfo.TenantUUID = "test-tenant"
		fakeClient := fake.NewClient(dk)

		versionMock := newMockVersionReconciler(t)
		versionMock.EXPECT().ReconcileOneAgent(anyCtx, mock.AnythingOfType("*dynakube.DynaKube"), mock.Anything, mock.Anything).Return(nil).Twice()

		connectionInfoMock := newMockConnectionInfoReconciler(t)
		connectionInfoMock.EXPECT().Reconcile(anyCtx, mock.Anything, mock.Anything).Return(nil).Twice()

		reconciler := &Reconciler{
			client:                   fakeClient,
			apiReader:                fakeClient,
			configmap:                k8sconfigmap.Query(fakeClient, fakeClient),
			daemonset:                k8sdaemonset.Query(fakeClient, fakeClient),
			versionReconciler:        versionMock,
			connectionInfoReconciler: connectionInfoMock,
		}

		// first reconcile creates the DaemonSet
		require.NoError(t, reconciler.Reconcile(ctx, dk, &dynatrace.Client{}, createTokens()))

		// simulate a past, transient API error that left the condition False
		k8sconditions.SetKubeAPIError(dk.Conditions(), oaConditionType, errors.New("transient"))
		require.True(t, meta.IsStatusConditionFalse(*dk.Conditions(), oaConditionType))

		// second reconcile finds nothing to update, but must still recover the condition
		require.NoError(t, reconciler.Reconcile(ctx, dk, &dynatrace.Client{}, createTokens()))

		assert.True(t, meta.IsStatusConditionTrue(*dk.Conditions(), oaConditionType))
	})

	t.Run("remove DaemonSet in case OneAgent is not needed + remove condition", func(t *testing.T) {
		dk := &dynakube.DynaKube{Name: dkName, Namespace: namespace}
		setDaemonSetCreatedCondition(dk.Conditions())
		fakeClient := fake.NewClient(dk, &appsv1.DaemonSet{Name: dk.OneAgent().GetDaemonsetName(), Namespace: dk.Namespace})

		reconciler := &Reconciler{
			client:                   fakeClient,
			apiReader:                fakeClient,
			configmap:                k8sconfigmap.Query(fakeClient, fakeClient),
			daemonset:                k8sdaemonset.Query(fakeClient, fakeClient),
			versionReconciler:        createVersionReconcilerMock(t),
			connectionInfoReconciler: createConnectionInfoReconcilerMock(t),
		}

		err := reconciler.Reconcile(ctx, dk, &dynatrace.Client{}, token.Tokens{})
		require.NoError(t, err)

		dsActual := &appsv1.DaemonSet{}
		err = fakeClient.Get(ctx, client.ObjectKey{Name: dk.OneAgent().GetDaemonsetName(), Namespace: namespace}, dsActual)
		require.Error(t, err)
		assert.True(t, k8serrors.IsNotFound(err))

		assert.Nil(t, meta.FindStatusCondition(*dk.Conditions(), oaConditionType))
	})

	t.Run("removing DaemonSet is safe even if its missing", func(t *testing.T) {
		dk := &dynakube.DynaKube{Name: dkName, Namespace: namespace}
		fakeClient := fake.NewClient(dk)

		reconciler := &Reconciler{
			client:                   fakeClient,
			apiReader:                fakeClient,
			configmap:                k8sconfigmap.Query(fakeClient, fakeClient),
			daemonset:                k8sdaemonset.Query(fakeClient, fakeClient),
			versionReconciler:        createVersionReconcilerMock(t),
			connectionInfoReconciler: createConnectionInfoReconcilerMock(t),
		}

		err := reconciler.Reconcile(ctx, dk, &dynatrace.Client{}, token.Tokens{})
		require.NoError(t, err)
	})

	t.Run("NoOneAgentCommunicationHostsError => bubble up error", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name: dkName, Namespace: namespace,
			Spec: dynakube.DynaKubeSpec{
				APIURL:      "https://ENVIRONMENTID.live.dynatrace.com/api",
				NetworkZone: "test",
				OneAgent: oneagent.Spec{
					CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
				},
			},
		}

		connInfoReconciler := newMockConnectionInfoReconciler(t)
		connInfoReconciler.On("Reconcile", anyCtx, mock.Anything, mock.Anything).Return(oaclient.NoCommunicationEndpointsError).Once()

		fakeClient := fake.NewClient()
		reconciler := &Reconciler{
			client:                   fakeClient,
			apiReader:                fakeClient,
			configmap:                k8sconfigmap.Query(fakeClient, fakeClient),
			daemonset:                k8sdaemonset.Query(fakeClient, fakeClient),
			connectionInfoReconciler: connInfoReconciler,
			versionReconciler:        createVersionReconcilerMock(t),
		}

		err := reconciler.Reconcile(ctx, dk, &dynatrace.Client{}, createTokens())
		require.ErrorIs(t, err, oaclient.NoCommunicationEndpointsError)
	})

	t.Run("version reconcile fail => return immediately and bubble up error", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Name: dkName, Namespace: namespace,
			Spec: dynakube.DynaKubeSpec{
				APIURL: "https://ENVIRONMENTID.live.dynatrace.com/api",
				OneAgent: oneagent.Spec{
					CloudNativeFullStack: &oneagent.CloudNativeFullStackSpec{},
				},
			},
		}

		versionReconciler := newMockVersionReconciler(t)
		versionReconciler.EXPECT().ReconcileOneAgent(anyCtx, dk, mock.Anything, mock.Anything).Return(errors.New("BOOM")).Once()

		fakeClient := fake.NewClient()
		reconciler := &Reconciler{
			client:                   fakeClient,
			apiReader:                fakeClient,
			configmap:                k8sconfigmap.Query(fakeClient, fakeClient),
			daemonset:                k8sdaemonset.Query(fakeClient, fakeClient),
			connectionInfoReconciler: newMockConnectionInfoReconciler(t),
			versionReconciler:        versionReconciler,
		}

		err := reconciler.Reconcile(ctx, dk, &dynatrace.Client{}, token.Tokens{})
		require.Error(t, err)
	})
}

func TestReconcileOneAgent_ReconcileOnEmptyEnvironmentAndDNSPolicy(t *testing.T) {
	ctx := t.Context()
	namespace := "dynatrace"
	dkName := "dynakube"

	dkSpec := dynakube.DynaKubeSpec{
		APIURL: "https://ENVIRONMENTID.live.dynatrace.com/api",
		Tokens: dkName,
		OneAgent: oneagent.Spec{
			ClassicFullStack: &oneagent.HostInjectSpec{
				DNSPolicy: corev1.DNSClusterFirstWithHostNet,
				Labels: map[string]string{
					"label_key": "label_value",
				},
				SecCompProfile: "test",
			},
		},
	}

	dk := &dynakube.DynaKube{
		Name: dkName, Namespace: namespace,
		Spec: dkSpec,
	}

	dk.Status.OneAgent.ConnectionInfo.TenantUUID = "test-tenant"

	fakeClient := fake.NewClient()
	dtClient := dynatrace.Client{}

	reconciler := &Reconciler{
		client:                   fakeClient,
		apiReader:                fakeClient,
		configmap:                k8sconfigmap.Query(fakeClient, fakeClient),
		daemonset:                k8sdaemonset.Query(fakeClient, fakeClient),
		connectionInfoReconciler: createConnectionInfoReconcilerMock(t),
		versionReconciler:        createVersionReconcilerMock(t),
	}

	err := reconciler.Reconcile(ctx, dk, &dtClient, createTokens())
	require.NoError(t, err)

	dsActual := &appsv1.DaemonSet{}
	err = fakeClient.Get(ctx, client.ObjectKey{Name: dk.OneAgent().GetDaemonsetName(), Namespace: namespace}, dsActual)
	require.NoError(t, err, "failed to get DaemonSet")
	assert.Equal(t, namespace, dsActual.Namespace, "wrong namespace")
	assert.Equal(t, dk.OneAgent().GetDaemonsetName(), dsActual.GetObjectMeta().GetName(), "wrong name")
	assert.Equal(t, corev1.DNSClusterFirstWithHostNet, dsActual.Spec.Template.Spec.DNSPolicy, "wrong policy")

	condition := meta.FindStatusCondition(*dk.Conditions(), oaConditionType)
	require.NotNil(t, condition)
	assert.Equal(t, metav1.ConditionTrue, condition.Status)
	assert.Equal(t, daemonSetCreatedReason, condition.Reason)
}

func TestReconcile_InstancesSet(t *testing.T) {
	const (
		namespace = "dynatrace"
		name      = "dynakube"
	)

	ctx := t.Context()

	base := dynakube.DynaKube{
		Name: name, Namespace: namespace,
		Spec: dynakube.DynaKubeSpec{
			APIURL: "https://ENVIRONMENTID.live.dynatrace.com/api",
			Tokens: name,
			OneAgent: oneagent.Spec{
				ClassicFullStack: &oneagent.HostInjectSpec{},
			},
		},
	}
	base.Status.OneAgent.ConnectionInfo.TenantUUID = "test-tenant"

	c := fake.NewClient()
	oldComponentVersion := "1.186.0.0-0"
	hostIP := "1.2.3.4"

	reconciler := &Reconciler{
		client:    c,
		apiReader: c,
		configmap: k8sconfigmap.Query(c, c),
		daemonset: k8sdaemonset.Query(c, c),
	}

	expectedLabels := map[string]string{
		k8slabel.AppNameLabel:      k8slabel.OneAgentComponentLabel,
		k8slabel.AppComponentLabel: "classicfullstack",
		k8slabel.AppCreatedByLabel: name,
		k8slabel.AppVersionLabel:   oldComponentVersion,
		k8slabel.AppManagedByLabel: version.AppName,
	}

	t.Run("Status.OneAgent.Instances set, if autoUpdate is true", func(t *testing.T) {
		dk := base.DeepCopy()
		reconciler.connectionInfoReconciler = createConnectionInfoReconcilerMock(t)
		reconciler.versionReconciler = createVersionReconcilerMock(t)
		dk.Status.OneAgent.Version = oldComponentVersion
		dsInfo := daemonset.NewClassicFullStack(dk, testClusterID)
		ds, err := dsInfo.BuildDaemonSet(t.Context())
		require.NoError(t, err)

		pod := &corev1.Pod{
			Status: corev1.PodStatus{
				ContainerStatuses: []corev1.ContainerStatus{},
			},
		}
		pod.Name = "oneagent-update-enabled"
		pod.Namespace = namespace
		pod.Labels = expectedLabels
		pod.Spec = ds.Spec.Template.Spec
		pod.Status.HostIP = hostIP
		err = reconciler.client.Create(ctx, pod)

		require.NoError(t, err)

		err = reconciler.Reconcile(ctx, dk, &dynatrace.Client{}, createTokens())

		require.NoError(t, err)
		assert.NotNil(t, dk.Status.OneAgent.Instances)
		assert.NotEmpty(t, dk.Status.OneAgent.Instances)
	})
	t.Run("Status.OneAgent.Instances set, if autoUpdate is false", func(t *testing.T) {
		dk := base.DeepCopy()

		reconciler.connectionInfoReconciler = createConnectionInfoReconcilerMock(t)
		reconciler.versionReconciler = createVersionReconcilerMock(t)
		dk.Spec.OneAgent.ClassicFullStack.Version = "version" //nolint:staticcheck
		dk.Status.OneAgent.Version = oldComponentVersion
		dsInfo := daemonset.NewClassicFullStack(dk, testClusterID)
		ds, err := dsInfo.BuildDaemonSet(t.Context())
		require.NoError(t, err)

		pod := &corev1.Pod{
			Status: corev1.PodStatus{
				ContainerStatuses: []corev1.ContainerStatus{},
			},
		}
		pod.Name = "oneagent-update-disabled"
		pod.Namespace = namespace
		pod.Labels = expectedLabels
		pod.Spec = ds.Spec.Template.Spec
		pod.Status.HostIP = hostIP

		err = reconciler.client.Create(ctx, pod)

		require.NoError(t, err)

		err = reconciler.Reconcile(ctx, dk, &dynatrace.Client{}, createTokens())

		require.NoError(t, err)
		assert.NotNil(t, dk.Status.OneAgent.Instances)
		assert.NotEmpty(t, dk.Status.OneAgent.Instances)
	})
}

func TestMigrationForDaemonSetWithoutAnnotation(t *testing.T) {
	dkKey := metav1.ObjectMeta{Name: "my-dynakube", Namespace: "my-namespace"}
	ds1 := &appsv1.DaemonSet{ObjectMeta: dkKey}
	r := Reconciler{apiReader: fake.NewClient()}

	dk := &dynakube.DynaKube{
		ObjectMeta: dkKey,
		Spec: dynakube.DynaKubeSpec{
			OneAgent: oneagent.Spec{
				HostMonitoring: &oneagent.HostInjectSpec{},
			},
		},
	}

	ds2, err := r.buildDesiredDaemonSet(t.Context(), dk)
	require.NoError(t, err)
	assert.NotEmpty(t, ds2.Annotations[hasher.AnnotationHash])

	assert.True(t, hasher.IsAnnotationDifferent(ds1, ds2))
}

func TestHasSpecChanged(t *testing.T) {
	tests := []struct {
		name     string
		expected bool
		mod      func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube)
	}{
		{
			name:     "hurga",
			expected: false,
			mod:      func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {},
		},
		{
			name:     "image present",
			expected: true,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				newDynakube.Status.OneAgent.ImageID = "docker.io/dynatrace/oneagent:1.234.345@sha256:7ece13a07a20c77a31cc36906a10ebc90bd47970905ee61e8ed491b7f4c5d62f"
			},
		},
		{
			name:     "image set but no change",
			expected: false,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				imageID := "docker.io/dynatrace/oneagent:1.234.345@sha256:7ece13a07a20c77a31cc36906a10ebc90bd47970905ee61e8ed491b7f4c5d62f"
				oldDynakube.Status.OneAgent.ImageID = imageID
				newDynakube.Status.OneAgent.ImageID = imageID
			},
		},

		{
			name:     "image changed",
			expected: true,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				oldDynakube.Status.OneAgent.ImageID = "registry.access.redhat.com/dynatrace/oneagent:1.233.345@sha256:6ece13a07a20c77a31cc36906a10ebc90bd47970905ee61e8ed491b7f4c5d62f"
				newDynakube.Status.OneAgent.ImageID = "docker.io/dynatrace/oneagent:1.234.345@sha256:7ece13a07a20c77a31cc36906a10ebc90bd47970905ee61e8ed491b7f4c5d62f"
			},
		},

		{
			name:     "argument removed",
			expected: true,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				oldDynakube.Spec.OneAgent.HostMonitoring.Args = []string{"INFRA_ONLY=1", "--set-host-property=OperatorVersion=snapshot"}
				newDynakube.Spec.OneAgent.HostMonitoring.Args = []string{"INFRA_ONLY=1"}
			},
		},

		{
			name:     "argument changed",
			expected: true,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				oldDynakube.Spec.OneAgent.HostMonitoring.Args = []string{"INFRA_ONLY=1"}
				newDynakube.Spec.OneAgent.HostMonitoring.Args = []string{"INFRA_ONLY=0"}
			},
		},

		{
			name:     "all arguments removed",
			expected: true,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				oldDynakube.Spec.OneAgent.HostMonitoring.Args = []string{"INFRA_ONLY=1"}
			},
		},

		{
			name:     "resources added",
			expected: true,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				newDynakube.Spec.OneAgent.HostMonitoring.OneAgentResources = newResourceRequirements()
			},
		},

		{
			name:     "resources removed",
			expected: true,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				oldDynakube.Spec.OneAgent.HostMonitoring.OneAgentResources = newResourceRequirements()
			},
		},

		{
			name:     "resources removed",
			expected: true,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				oldDynakube.Spec.OneAgent.HostMonitoring.OneAgentResources = newResourceRequirements()
			},
		},

		{
			name:     "priority class added",
			expected: true,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				newDynakube.Spec.OneAgent.HostMonitoring.PriorityClassName = "class"
			},
		},

		{
			name:     "priority class removed",
			expected: true,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				oldDynakube.Spec.OneAgent.HostMonitoring.PriorityClassName = "class"
			},
		},

		{
			name:     "priority class set but no change",
			expected: false,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				oldDynakube.Spec.OneAgent.HostMonitoring.PriorityClassName = "class"
				newDynakube.Spec.OneAgent.HostMonitoring.PriorityClassName = "class"
			},
		},

		{
			name:     "priority class changed",
			expected: true,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				oldDynakube.Spec.OneAgent.HostMonitoring.PriorityClassName = "some class"
				newDynakube.Spec.OneAgent.HostMonitoring.PriorityClassName = "other class"
			},
		},

		{
			name:     "dns policy added",
			expected: true,
			mod: func(oldDynakube *dynakube.DynaKube, newDynakube *dynakube.DynaKube) {
				newDynakube.Spec.OneAgent.HostMonitoring.DNSPolicy = corev1.DNSClusterFirst
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r := Reconciler{apiReader: fake.NewClient()}
			key := metav1.ObjectMeta{Name: "my-oneagent", Namespace: "my-namespace"}
			oldInstance := &dynakube.DynaKube{
				ObjectMeta: key,
				Spec: dynakube.DynaKubeSpec{
					OneAgent: oneagent.Spec{
						HostMonitoring: &oneagent.HostInjectSpec{},
					},
				},
			}
			newInstance := &dynakube.DynaKube{
				ObjectMeta: key,
				Spec: dynakube.DynaKubeSpec{
					OneAgent: oneagent.Spec{
						HostMonitoring: &oneagent.HostInjectSpec{},
					},
				},
			}
			test.mod(oldInstance, newInstance)
			ds1, err := r.buildDesiredDaemonSet(t.Context(), oldInstance)
			require.NoError(t, err)

			ds2, err := r.buildDesiredDaemonSet(t.Context(), newInstance)
			require.NoError(t, err)

			assert.NotEmpty(t, ds1.Annotations[hasher.AnnotationHash])
			assert.NotEmpty(t, ds2.Annotations[hasher.AnnotationHash])

			assert.Equal(t, test.expected, hasher.IsAnnotationDifferent(ds1, ds2))
		})
	}
}

func TestNewDaemonset_Affinity(t *testing.T) {
	t.Run("adds correct affinities", func(t *testing.T) {
		r := Reconciler{apiReader: fake.NewClient()}
		dk := newDynaKube()
		ds, err := r.buildDesiredDaemonSet(t.Context(), dk)

		require.NoError(t, err)
		assert.NotNil(t, ds)

		affinity := ds.Spec.Template.Spec.Affinity

		assert.NotContains(t, affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms, corev1.NodeSelectorTerm{
			MatchExpressions: []corev1.NodeSelectorRequirement{
				{
					Key:      "beta.kubernetes.io/arch",
					Operator: corev1.NodeSelectorOpIn,
					Values:   []string{"amd64", "arm64", "ppc64le", "s390x"},
				},
				{
					Key:      "beta.kubernetes.io/os",
					Operator: corev1.NodeSelectorOpIn,
					Values:   []string{"linux"},
				},
			},
		})
		assert.Contains(t, affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms, corev1.NodeSelectorTerm{
			MatchExpressions: []corev1.NodeSelectorRequirement{
				{
					Key:      "kubernetes.io/arch",
					Operator: corev1.NodeSelectorOpIn,
					Values:   []string{"amd64", "arm64", "ppc64le", "s390x"},
				},
				{
					Key:      "kubernetes.io/os",
					Operator: corev1.NodeSelectorOpIn,
					Values:   []string{"linux"},
				},
			},
		})
	})
}

func newResourceRequirements() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Limits: corev1.ResourceList{
			"cpu":    parseQuantity("10m"),
			"memory": parseQuantity("100Mi"),
		},
		Requests: corev1.ResourceList{
			"cpu":    parseQuantity("20m"),
			"memory": parseQuantity("200Mi"),
		},
	}
}

func parseQuantity(s string) resource.Quantity {
	q, _ := resource.ParseQuantity(s)

	return q
}

func newDynaKube() *dynakube.DynaKube {
	return &dynakube.DynaKube{
		Kind:       "DynaKube",
		APIVersion: "dynatrace.com/v1beta1",
		Name:       "my-oneagent",
		Namespace:  "my-namespace",
		UID:        "69e98f18-805a-42de-84b5-3eae66534f75",
		Spec: dynakube.DynaKubeSpec{
			OneAgent: oneagent.Spec{
				HostMonitoring: &oneagent.HostInjectSpec{},
			},
		},
	}
}

func TestInstanceStatus(t *testing.T) {
	setup := func(t *testing.T, modifyPod ...func(*corev1.Pod)) (*Reconciler, *dynakube.DynaKube) {
		t.Helper()

		namespace := "dynatrace"
		dkName := "dynakube"

		dk := &dynakube.DynaKube{
			Name: dkName, Namespace: namespace,
			Spec: dynakube.DynaKubeSpec{
				APIURL: "https://ENVIRONMENTID.live.dynatrace.com/api",
				Tokens: dkName,
				OneAgent: oneagent.Spec{
					HostMonitoring: &oneagent.HostInjectSpec{},
				},
			},
		}

		// use the same labels getOneagentPods selects on, so the pod is guaranteed to be found
		podLabels := k8slabel.NewAppLabels(k8slabel.OneAgentComponentLabel, dk.Name,
			deploymentmetadata.GetOneAgentDeploymentType(dk), dk.OneAgent().GetVersion())

		pod := &corev1.Pod{
			Name:      "test-pod-1",
			Namespace: namespace,
			Labels:    podLabels.BuildLabels(),
			Spec: corev1.PodSpec{
				NodeName: "node-1",
			},
			Status: corev1.PodStatus{
				HostIP: "123.123.123.123",
			},
		}

		for _, modify := range modifyPod {
			modify(pod)
		}

		fakeClient := fake.NewClient(dk, pod)

		return &Reconciler{
			client:    fakeClient,
			apiReader: fakeClient,
			configmap: k8sconfigmap.Query(fakeClient, fakeClient),
			daemonset: k8sdaemonset.Query(fakeClient, fakeClient),
		}, dk
	}

	t.Run("reconcileInstanceStatuses is idempotent", func(t *testing.T) {
		reconciler, dk := setup(t)

		require.NoError(t, reconciler.reconcileInstanceStatuses(t.Context(), dk))
		assert.NotEmpty(t, dk.Status.OneAgent.Instances)
		instances := dk.Status.OneAgent.Instances

		require.NoError(t, reconciler.reconcileInstanceStatuses(t.Context(), dk))
		assert.Equal(t, instances, dk.Status.OneAgent.Instances)
	})

	t.Run("nil timestamp => instances reconciled", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			reconciler, dk := setup(t)

			require.NoError(t, reconciler.updateInstancesStatus(t.Context(), dk))

			assert.NotEmpty(t, dk.Status.OneAgent.Instances)
			require.NotNil(t, dk.Status.OneAgent.LastInstanceStatusUpdate)
			assert.Equal(t, time.Now(), dk.Status.OneAgent.LastInstanceStatusUpdate.Time)
		})
	})

	t.Run("only reconcile again after at least interval has been reached", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			reconciler, dk := setup(t)

			lastUpdate := metav1.Now()
			dk.Status.OneAgent.LastInstanceStatusUpdate = &lastUpdate
			dk.Status.OneAgent.Instances = nil

			synctest.Sleep(defaultUpdateInterval - time.Nanosecond)

			require.NoError(t, reconciler.updateInstancesStatus(t.Context(), dk))

			assert.Empty(t, dk.Status.OneAgent.Instances)
			assert.Equal(t, lastUpdate, *dk.Status.OneAgent.LastInstanceStatusUpdate)

			synctest.Sleep(time.Nanosecond)

			require.NoError(t, reconciler.updateInstancesStatus(t.Context(), dk))

			assert.NotEmpty(t, dk.Status.OneAgent.Instances)
			require.NotNil(t, dk.Status.OneAgent.LastInstanceStatusUpdate)
			assert.Equal(t, time.Now(), dk.Status.OneAgent.LastInstanceStatusUpdate.Time)
		})
	})

	t.Run("pods with wrong labels => no instances", func(t *testing.T) {
		reconciler, dk := setup(t, func(pod *corev1.Pod) {
			pod.Labels = map[string]string{
				"wrongLabel": "dynatrace-operator",
			}
		})

		require.NoError(t, reconciler.reconcileInstanceStatuses(t.Context(), dk))
		assert.Empty(t, dk.Status.OneAgent.Instances)
	})
}

func TestReconcile_OneAgentConfigMap(t *testing.T) {
	const (
		testTenantUUID      = "test-uuid"
		testTenantEndpoints = "test-endpoints"
	)

	ctx := t.Context()
	dk := newDynaKube()
	dk.Status = dynakube.DynaKubeStatus{
		OneAgent: oneagent.Status{
			ConnectionInfo: types.ConnectionInfo{
				TenantUUID: testTenantUUID,
				Endpoints:  testTenantEndpoints,
			},
		},
	}

	fakeClient := fake.NewClient(
		dk)

	t.Run("create OneAgent connection info ConfigMap", func(t *testing.T) {
		reconciler := Reconciler{
			client:                   fakeClient,
			apiReader:                fakeClient,
			configmap:                k8sconfigmap.Query(fakeClient, fakeClient),
			daemonset:                k8sdaemonset.Query(fakeClient, fakeClient),
			versionReconciler:        createVersionReconcilerMock(t),
			connectionInfoReconciler: createConnectionInfoReconcilerMock(t),
		}

		err := reconciler.Reconcile(ctx, dk, &dynatrace.Client{}, createTokens())
		require.NoError(t, err)

		var actual corev1.ConfigMap
		err = fakeClient.Get(ctx, client.ObjectKey{Name: dk.OneAgent().GetConnectionInfoConfigMapName(), Namespace: dk.Namespace}, &actual)
		require.NoError(t, err)
		assert.Equal(t, testTenantUUID, actual.Data[connectioninfo.TenantUUIDKey])
		assert.Equal(t, testTenantEndpoints, actual.Data[connectioninfo.CommunicationEndpointsKey])
	})
}

func TestPGCConfigHash(t *testing.T) {
	const testNamespace = "test-namespace"
	const testDynakubeName = "test-dynakube"

	dk := &dynakube.DynaKube{
		Name: testDynakubeName, Namespace: testNamespace,
	}

	t.Run("secret not found returns empty hash", func(t *testing.T) {
		fakeClient := fake.NewClient()
		r := &Reconciler{apiReader: fakeClient}

		hash, err := r.getProcessGroupConfigHash(t.Context(), dk)
		require.NoError(t, err)
		assert.Empty(t, hash)
	})

	t.Run("secret found returns hash of pgc data", func(t *testing.T) {
		pgcData := []byte("some-pgc-content")
		secret := &corev1.Secret{
			Name:      bootstrapperconfig.GetSourceConfigSecretName(testDynakubeName),
			Namespace: testNamespace,
			Data: map[string][]byte{
				bootstrapperconfig.DeclarativeInputFileName: pgcData,
			},
		}
		fakeClient := fake.NewClient(secret)
		r := &Reconciler{apiReader: fakeClient}

		hash, err := r.getProcessGroupConfigHash(t.Context(), dk)
		require.NoError(t, err)

		expectedHash, err := hasher.GenerateHash(pgcData)
		require.NoError(t, err)
		assert.Equal(t, expectedHash, hash)
	})

	t.Run("secret found but no pgc data returns empty hash", func(t *testing.T) {
		secret := &corev1.Secret{
			Name:      bootstrapperconfig.GetSourceConfigSecretName(testDynakubeName),
			Namespace: testNamespace,
		}
		fakeClient := fake.NewClient(secret)
		r := &Reconciler{apiReader: fakeClient}

		hash, err := r.getProcessGroupConfigHash(t.Context(), dk)
		require.NoError(t, err)
		assert.Empty(t, hash)
	})
}

func TestGetActiveGateTLSCertHash(t *testing.T) {
	const testNamespace = "test-namespace"
	const testDynakubeName = "test-dynakube"

	dk := &dynakube.DynaKube{
		Name: testDynakubeName, Namespace: testNamespace,
		Spec: dynakube.DynaKubeSpec{
			ActiveGate: activegate.Spec{Capabilities: []activegate.CapabilityDisplayName{activegate.RoutingCapability.DisplayName}},
		},
	}

	newSecret := func(data map[string][]byte) *corev1.Secret {
		return &corev1.Secret{
			Name:      dk.ActiveGate().GetTLSSecretName(),
			Namespace: testNamespace,
			Data:      data,
		}
	}

	t.Run("no activegate cert returns empty hash", func(t *testing.T) {
		r := &Reconciler{apiReader: fake.NewClient()}

		hash, err := r.getActiveGateTLSCertHash(t.Context(), &dynakube.DynaKube{Name: testDynakubeName, Namespace: testNamespace})
		require.NoError(t, err)
		assert.Empty(t, hash)
	})

	t.Run("secret not found returns empty hash", func(t *testing.T) {
		r := &Reconciler{apiReader: fake.NewClient()}

		hash, err := r.getActiveGateTLSCertHash(t.Context(), dk)
		require.NoError(t, err)
		assert.Empty(t, hash)
	})

	t.Run("secret found returns hash of server.crt", func(t *testing.T) {
		certData := []byte("some-tls-cert")
		r := &Reconciler{apiReader: fake.NewClient(newSecret(map[string][]byte{consts.TLSServerCrtDataName: certData}))}

		hash, err := r.getActiveGateTLSCertHash(t.Context(), dk)
		require.NoError(t, err)

		expectedHash, err := hasher.GenerateSecureHash(certData)
		require.NoError(t, err)
		assert.Equal(t, expectedHash, hash)
	})

	t.Run("hash only depends on server.crt", func(t *testing.T) {
		r1 := &Reconciler{apiReader: fake.NewClient(newSecret(map[string][]byte{
			consts.TLSServerCrtDataName: []byte("cert"),
			corev1.TLSCertKey:           []byte("cert-1"),
			corev1.TLSPrivateKeyKey:     []byte("key-1"),
		}))}
		r2 := &Reconciler{apiReader: fake.NewClient(newSecret(map[string][]byte{
			consts.TLSServerCrtDataName: []byte("cert"),
			corev1.TLSCertKey:           []byte("cert-2"),
			corev1.TLSPrivateKeyKey:     []byte("key-2"),
		}))}

		hash1, err := r1.getActiveGateTLSCertHash(t.Context(), dk)
		require.NoError(t, err)
		hash2, err := r2.getActiveGateTLSCertHash(t.Context(), dk)
		require.NoError(t, err)

		assert.NotEmpty(t, hash1)
		assert.Equal(t, hash1, hash2)
	})

	t.Run("secret without server.crt returns empty hash", func(t *testing.T) {
		r := &Reconciler{apiReader: fake.NewClient(newSecret(map[string][]byte{corev1.TLSCertKey: []byte("cert")}))}

		hash, err := r.getActiveGateTLSCertHash(t.Context(), dk)
		require.NoError(t, err)
		assert.Empty(t, hash)
	})

	t.Run("routing disabled returns empty hash", func(t *testing.T) {
		kubeMonDK := &dynakube.DynaKube{
			Name: testDynakubeName, Namespace: testNamespace,
			Spec: dynakube.DynaKubeSpec{
				ActiveGate: activegate.Spec{Capabilities: []activegate.CapabilityDisplayName{activegate.KubeMonCapability.DisplayName}},
			},
		}
		r := &Reconciler{apiReader: fake.NewClient(newSecret(map[string][]byte{consts.TLSServerCrtDataName: []byte("cert")}))}

		hash, err := r.getActiveGateTLSCertHash(t.Context(), kubeMonDK)
		require.NoError(t, err)
		assert.Empty(t, hash)
	})
}

func TestGetTrustedCAsHash(t *testing.T) {
	const testNamespace = "test-namespace"
	const testDynakubeName = "test-dynakube"
	const trustedCAsName = "test-trusted-ca"

	dk := &dynakube.DynaKube{
		Name: testDynakubeName, Namespace: testNamespace,
		Spec: dynakube.DynaKubeSpec{TrustedCAs: trustedCAsName},
	}

	t.Run("configmap not found returns empty hash", func(t *testing.T) {
		r := &Reconciler{apiReader: fake.NewClient()}

		hash, err := r.getTrustedCAsHash(t.Context(), dk)
		require.NoError(t, err)
		assert.Empty(t, hash)
	})

	t.Run("configmap found returns hash of certs", func(t *testing.T) {
		caData := "some-ca"
		configMap := &corev1.ConfigMap{
			Name:      trustedCAsName,
			Namespace: testNamespace,
			Data:      map[string]string{dynakube.TrustedCAKey: caData},
		}
		r := &Reconciler{apiReader: fake.NewClient(configMap)}

		hash, err := r.getTrustedCAsHash(t.Context(), dk)
		require.NoError(t, err)

		expectedHash, err := hasher.GenerateSecureHash([]byte(caData))
		require.NoError(t, err)
		assert.Equal(t, expectedHash, hash)
	})
}

func TestBuildDesiredDaemonSet_ProxyHash(t *testing.T) {
	build := func(t *testing.T, proxy *types.ValueSource, statusHash string) *appsv1.DaemonSet {
		t.Helper()

		dk := newDynaKube()
		dk.Spec.Proxy = proxy
		dk.Status.ProxyURLHash = statusHash // set by the proxy reconciler

		r := Reconciler{apiReader: fake.NewClient()}

		ds, err := r.buildDesiredDaemonSet(t.Context(), dk)
		require.NoError(t, err)

		return ds
	}

	t.Run("annotation is not set without proxy", func(t *testing.T) {
		ds := build(t, nil, "")

		assert.NotContains(t, ds.Spec.Template.Annotations, daemonset.AnnotationProxyHash)
	})

	t.Run("annotation is not set without proxy, even if status hash is stale", func(t *testing.T) {
		ds := build(t, nil, "stale-hash")

		assert.NotContains(t, ds.Spec.Template.Annotations, daemonset.AnnotationProxyHash)
	})

	t.Run("annotation is not set with empty proxy value", func(t *testing.T) {
		ds := build(t, &types.ValueSource{}, "some-hash")

		assert.NotContains(t, ds.Spec.Template.Annotations, daemonset.AnnotationProxyHash)
	})

	t.Run("annotation holds the proxy hash from status", func(t *testing.T) {
		ds := build(t, &types.ValueSource{Value: "http://proxy"}, "hash-1")

		assert.Equal(t, "hash-1", ds.Spec.Template.Annotations[daemonset.AnnotationProxyHash])
	})

	t.Run("annotation holds the proxy hash from status when proxy comes from a secret", func(t *testing.T) {
		ds := build(t, &types.ValueSource{ValueFrom: "proxy-secret"}, "hash-1")

		assert.Equal(t, "hash-1", ds.Spec.Template.Annotations[daemonset.AnnotationProxyHash])
	})

	t.Run("daemonset hash changes only when proxy hash changes", func(t *testing.T) {
		proxy := &types.ValueSource{Value: "http://proxy"}

		base := build(t, proxy, "hash-1").Annotations[hasher.AnnotationHash]

		assert.Equal(t, base, build(t, proxy, "hash-1").Annotations[hasher.AnnotationHash])
		assert.NotEqual(t, base, build(t, proxy, "hash-2").Annotations[hasher.AnnotationHash])
		assert.NotEqual(t, base, build(t, nil, "").Annotations[hasher.AnnotationHash])
	})
}

func TestBuildDesiredDaemonSet_CertHashes(t *testing.T) {
	const trustedCAsName = "test-trusted-ca"

	newDK := func() *dynakube.DynaKube {
		dk := newDynaKube()
		dk.Spec.TrustedCAs = trustedCAsName
		dk.Spec.ActiveGate = activegate.Spec{Capabilities: []activegate.CapabilityDisplayName{activegate.RoutingCapability.DisplayName}}

		return dk
	}

	buildDS := func(t *testing.T, cert, ca string) *appsv1.DaemonSet {
		dk := newDK()
		secret := &corev1.Secret{
			Name:      dk.ActiveGate().GetTLSSecretName(),
			Namespace: dk.Namespace,
			Data:      map[string][]byte{consts.TLSServerCrtDataName: []byte(cert)},
		}
		configMap := &corev1.ConfigMap{
			Name:      trustedCAsName,
			Namespace: dk.Namespace,
			Data:      map[string]string{dynakube.TrustedCAKey: ca},
		}
		r := Reconciler{apiReader: fake.NewClient(secret, configMap)}

		ds, err := r.buildDesiredDaemonSet(t.Context(), dk)
		require.NoError(t, err)

		return ds
	}

	t.Run("annotations are not set without activegate cert and trustedCAs", func(t *testing.T) {
		r := Reconciler{apiReader: fake.NewClient()}

		ds, err := r.buildDesiredDaemonSet(t.Context(), newDynaKube())
		require.NoError(t, err)
		assert.NotContains(t, ds.Spec.Template.Annotations, daemonset.AnnotationActiveGateTLSCertHash)
		assert.NotContains(t, ds.Spec.Template.Annotations, daemonset.AnnotationTrustedCAHash)
	})

	t.Run("annotations are set", func(t *testing.T) {
		ds := buildDS(t, "cert", "ca")

		assert.NotEmpty(t, ds.Spec.Template.Annotations[daemonset.AnnotationActiveGateTLSCertHash])
		assert.NotEmpty(t, ds.Spec.Template.Annotations[daemonset.AnnotationTrustedCAHash])
	})

	t.Run("daemonset hash changes when cert or trustedCAs change", func(t *testing.T) {
		base := buildDS(t, "cert-1", "ca-1").Annotations[hasher.AnnotationHash]

		assert.Equal(t, base, buildDS(t, "cert-1", "ca-1").Annotations[hasher.AnnotationHash])
		assert.NotEqual(t, base, buildDS(t, "cert-2", "ca-1").Annotations[hasher.AnnotationHash])
		assert.NotEqual(t, base, buildDS(t, "cert-1", "ca-2").Annotations[hasher.AnnotationHash])
	})

	t.Run("annotations are not set when secret and configmap are missing", func(t *testing.T) {
		r := Reconciler{apiReader: fake.NewClient()}

		ds, err := r.buildDesiredDaemonSet(t.Context(), newDK())
		require.NoError(t, err)
		assert.NotContains(t, ds.Spec.Template.Annotations, daemonset.AnnotationActiveGateTLSCertHash)
		assert.NotContains(t, ds.Spec.Template.Annotations, daemonset.AnnotationTrustedCAHash)
	})

	t.Run("activegate cert annotation only follows server.crt", func(t *testing.T) {
		build := func(serverCrt, tlsCrt string) string {
			dk := newDK()
			secret := &corev1.Secret{
				Name:      dk.ActiveGate().GetTLSSecretName(),
				Namespace: dk.Namespace,
				Data: map[string][]byte{
					corev1.TLSCertKey:           []byte(tlsCrt),
					consts.TLSServerCrtDataName: []byte(serverCrt),
				},
			}
			r := Reconciler{apiReader: fake.NewClient(secret)}

			ds, err := r.buildDesiredDaemonSet(t.Context(), dk)
			require.NoError(t, err)

			return ds.Spec.Template.Annotations[daemonset.AnnotationActiveGateTLSCertHash]
		}

		base := build("server-cert-1", "tls-cert-1")
		require.NotEmpty(t, base)

		assert.NotEqual(t, base, build("server-cert-2", "tls-cert-1"))
		assert.Equal(t, base, build("server-cert-1", "tls-cert-2"))
	})
}

func createConnectionInfoReconcilerMock(t *testing.T) connectionInfoReconciler {
	m := newMockConnectionInfoReconciler(t)
	m.EXPECT().Reconcile(anyCtx, mock.Anything, mock.Anything).Return(nil).Once()

	return m
}

func createVersionReconcilerMock(t *testing.T) versionReconciler {
	m := newMockVersionReconciler(t)
	m.EXPECT().ReconcileOneAgent(anyCtx, mock.AnythingOfType("*dynakube.DynaKube"), mock.Anything, mock.Anything).Return(nil).Once()

	return m
}

func createTokens() token.Tokens {
	return token.Tokens{
		token.APIKey: &token.Token{Value: "sdfsdf"},
	}
}
