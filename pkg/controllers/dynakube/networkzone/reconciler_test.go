// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package networkzone

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/core"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/settings"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sconditions"
	settingsmock "github.com/Dynatrace/dynatrace-operator/test/mocks/pkg/clients/dynatrace/settings"
	pkgerrors "github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var anyCtx = mock.MatchedBy(func(context.Context) bool { return true })

func TestIsReady(t *testing.T) {
	tests := []struct {
		name   string
		cond   metav1.Condition
		expect bool
	}{
		{"wrong condition", metav1.Condition{Type: "Foo", Status: "True"}, true},
		{"condition true", metav1.Condition{Type: conditionType, Status: "True"}, true},
		{"insufficient permissions", metav1.Condition{Type: conditionType, Status: "False", Reason: reasonInsufficientPermissions}, true},
		{"other reason", metav1.Condition{Type: conditionType, Status: "False", Reason: "Bad"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dk := &dynakube.DynaKube{}
			dk.Status.Conditions = []metav1.Condition{tt.cond}
			assert.Equal(t, tt.expect, IsReady(dk))
		})
	}
}

func TestReconcile(t *testing.T) {
	const kubeSystemUUID = "test-uuid"
	newDynaKube := func() *dynakube.DynaKube {
		return &dynakube.DynaKube{
			Name:       "dynakube",
			Namespace:  "test",
			Generation: 123,
			Spec: dynakube.DynaKubeSpec{
				OperatorManagedNetworkZone: &dynakube.OperatorManagedNetworkZone{
					ID:           "nz",
					FallbackMode: dynakube.NZFallbackModeNone,
				},
			},
			Status: dynakube.DynaKubeStatus{
				KubeSystemUUID: kubeSystemUUID,
				APIToken:       dynakube.APITokenStatus{Platform: new(true)},
			},
		}
	}

	assertConditionFalse := func(t *testing.T, dk *dynakube.DynaKube, reason string) {
		t.Helper()
		cond := meta.FindStatusCondition(dk.Status.Conditions, conditionType)
		require.NotNil(t, cond)
		assert.Equal(t, metav1.ConditionFalse, cond.Status)
		assert.Equal(t, reason, cond.Reason)
		assert.EqualValues(t, 123, cond.ObservedGeneration)
	}

	assertConditionTrue := func(t *testing.T, dk *dynakube.DynaKube) {
		t.Helper()
		cond := meta.FindStatusCondition(dk.Status.Conditions, conditionType)
		require.NotNil(t, cond)
		assert.Equal(t, metav1.ConditionTrue, cond.Status)
		assert.EqualValues(t, 123, cond.ObservedGeneration)
	}

	t.Run("skip non-managed", func(t *testing.T) {
		dk := &dynakube.DynaKube{}
		setErrorCondition(dk, "brokey", "bad")

		require.NoError(t, (&Reconciler{}).Reconcile(t.Context(), nil, dk))
		assert.Nil(t, meta.FindStatusCondition(dk.Status.Conditions, conditionType), "condition was not removed")
	})

	t.Run("skip missing optional scopes", func(t *testing.T) {
		dk := newDynaKube()
		dk.Status.APIToken.Platform = new(false)

		require.NoError(t, (&Reconciler{}).Reconcile(t.Context(), nil, dk))
		assertConditionFalse(t, dk, reasonInsufficientPermissions)
	})

	t.Run("handle bad request on read", func(t *testing.T) {
		dk := newDynaKube()

		clt := settingsmock.NewClient(t)
		clt.EXPECT().GetNetworkZone(anyCtx, "nz").Return(settings.NetworkZone{}, &core.HTTPError{StatusCode: http.StatusBadRequest})

		require.NoError(t, (&Reconciler{}).Reconcile(t.Context(), clt, dk))
		assertConditionFalse(t, dk, reasonInsufficientPermissions)
	})

	t.Run("handle missing read permission", func(t *testing.T) {
		dk := newDynaKube()

		clt := settingsmock.NewClient(t)
		clt.EXPECT().GetNetworkZone(anyCtx, "nz").Return(settings.NetworkZone{}, &core.HTTPError{StatusCode: http.StatusForbidden})

		require.NoError(t, (&Reconciler{}).Reconcile(t.Context(), clt, dk))
		assertConditionFalse(t, dk, reasonInsufficientPermissions)
	})

	t.Run("handle generic read API error", func(t *testing.T) {
		dk := newDynaKube()

		clt := settingsmock.NewClient(t)
		clt.EXPECT().GetNetworkZone(anyCtx, "nz").Return(settings.NetworkZone{}, &core.HTTPError{StatusCode: http.StatusTeapot})

		require.Error(t, (&Reconciler{}).Reconcile(t.Context(), clt, dk))
		assertConditionFalse(t, dk, k8sconditions.DynatraceAPIErrorReason)
	})

	t.Run("create network zone", func(t *testing.T) {
		dk := newDynaKube()

		clt := settingsmock.NewClient(t)
		clt.EXPECT().GetNetworkZone(anyCtx, "nz").Return(settings.NetworkZone{}, &core.HTTPError{StatusCode: http.StatusNotFound})
		clt.EXPECT().CreateNetworkZone(anyCtx, settings.NetworkZone{
			ID:           "nz",
			FallbackMode: settings.FallbackModeNone,
			Description:  kubeSystemUUID,
		}).Return("id", nil)

		require.NoError(t, (&Reconciler{}).Reconcile(t.Context(), clt, dk))
		assertConditionTrue(t, dk)
	})

	t.Run("handle bad request on write", func(t *testing.T) {
		dk := newDynaKube()

		clt := settingsmock.NewClient(t)
		clt.EXPECT().GetNetworkZone(anyCtx, "nz").Return(settings.NetworkZone{}, nil)
		clt.EXPECT().CreateNetworkZone(anyCtx, settings.NetworkZone{
			ID:           "nz",
			FallbackMode: settings.FallbackModeNone,
			Description:  kubeSystemUUID,
		}).Return("id", &core.HTTPError{StatusCode: http.StatusBadRequest})

		require.NoError(t, (&Reconciler{}).Reconcile(t.Context(), clt, dk))
		assertConditionFalse(t, dk, reasonInsufficientPermissions)
	})

	t.Run("handle missing write permissions", func(t *testing.T) {
		dk := newDynaKube()

		clt := settingsmock.NewClient(t)
		clt.EXPECT().GetNetworkZone(anyCtx, "nz").Return(settings.NetworkZone{}, nil)
		clt.EXPECT().CreateNetworkZone(anyCtx, settings.NetworkZone{
			ID:           "nz",
			FallbackMode: settings.FallbackModeNone,
			Description:  kubeSystemUUID,
		}).Return("id", &core.HTTPError{StatusCode: http.StatusForbidden})

		require.NoError(t, (&Reconciler{}).Reconcile(t.Context(), clt, dk))
		assertConditionFalse(t, dk, reasonInsufficientPermissions)
	})

	t.Run("handle generic write API error", func(t *testing.T) {
		dk := newDynaKube()

		clt := settingsmock.NewClient(t)
		clt.EXPECT().GetNetworkZone(anyCtx, "nz").Return(settings.NetworkZone{}, nil)
		clt.EXPECT().CreateNetworkZone(anyCtx, settings.NetworkZone{
			ID:           "nz",
			FallbackMode: settings.FallbackModeNone,
			Description:  kubeSystemUUID,
		}).Return("id", &core.HTTPError{StatusCode: http.StatusTeapot})

		require.Error(t, (&Reconciler{}).Reconcile(t.Context(), clt, dk))
		assertConditionFalse(t, dk, k8sconditions.DynatraceAPIErrorReason)
	})

	t.Run("update network zone", func(t *testing.T) {
		tests := []struct {
			name string
			nz   settings.NetworkZone
		}{
			{"fallback mode diff", settings.NetworkZone{FallbackMode: settings.FallbackModeAnyActiveGate, Description: kubeSystemUUID}},
			{"description diff", settings.NetworkZone{FallbackMode: settings.FallbackModeNone, Description: "foo"}},
			{"alternative zones", settings.NetworkZone{FallbackMode: settings.FallbackModeNone, Description: kubeSystemUUID, AlternativeZones: []string{"foo"}}},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				dk := newDynaKube()
				tt.nz.ID = dk.Spec.OperatorManagedNetworkZone.ID

				clt := settingsmock.NewClient(t)
				clt.EXPECT().GetNetworkZone(anyCtx, "nz").Return(tt.nz, nil)
				clt.EXPECT().CreateNetworkZone(anyCtx, settings.NetworkZone{
					ID:           "nz",
					FallbackMode: settings.FallbackModeNone,
					Description:  kubeSystemUUID,
				}).Return("id", nil)

				require.NoError(t, (&Reconciler{}).Reconcile(t.Context(), clt, dk))
				assertConditionTrue(t, dk)
			})
		}
	})

	t.Run("no change", func(t *testing.T) {
		dk := newDynaKube()

		clt := settingsmock.NewClient(t)
		clt.EXPECT().GetNetworkZone(anyCtx, "nz").Return(settings.NetworkZone{FallbackMode: settings.FallbackModeNone, Description: kubeSystemUUID}, nil)

		require.NoError(t, (&Reconciler{}).Reconcile(t.Context(), clt, dk))
		assertConditionTrue(t, dk)
	})
}

func Test_safeUnwrap(t *testing.T) {
	require.EqualError(t, safeUnwrap(errors.New("test")), "test")
	require.EqualError(t, safeUnwrap(fmt.Errorf("wrap: %w", errors.New("test"))), "test")
	require.EqualError(t, safeUnwrap(pkgerrors.Wrap(errors.New("test"), "wrap")), "test")
	require.EqualError(t, safeUnwrap(fmt.Errorf("wrappy: %w", pkgerrors.Wrap(errors.New("test"), "wrap"))), "test")
	require.EqualError(t, safeUnwrap(&url.Error{Err: &net.OpError{Err: errors.New("test")}}), "test")
}
