// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package access

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

type fakeDelegate struct {
	calls int
}

func (f *fakeDelegate) ValidateCreate(context.Context, runtime.Object) (admission.Warnings, error) {
	f.calls++

	return admission.Warnings{"delegated"}, nil
}

func (f *fakeDelegate) ValidateUpdate(context.Context, runtime.Object, runtime.Object) (admission.Warnings, error) {
	f.calls++

	return admission.Warnings{"delegated"}, nil
}

func (f *fakeDelegate) ValidateDelete(context.Context, runtime.Object) (admission.Warnings, error) {
	f.calls++

	return nil, nil
}

func requestContext(user string) context.Context {
	return admission.NewContextWithRequest(context.Background(), admission.Request{
		AdmissionRequest: admissionv1.AdmissionRequest{
			UserInfo: authenticationv1.UserInfo{Username: user, Groups: []string{"g"}},
		},
	})
}

func clientAnswering(allowed bool, captured *authorizationv1.SubjectAccessReview) client.Client {
	return fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Create: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.CreateOption) error {
			sar := obj.(*authorizationv1.SubjectAccessReview)
			if captured != nil {
				*captured = *sar.DeepCopy()
			}

			sar.Status.Allowed = allowed

			return nil
		},
	}).Build()
}

func TestAuthorizer(t *testing.T) {
	t.Run("disabled delegates without checking", func(t *testing.T) {
		delegate := &fakeDelegate{}
		v := NewAuthorizer(clientAnswering(false, nil), "dynatrace", false).Wrap(delegate, "dynakubes")

		_, err := v.ValidateCreate(context.Background(), nil)

		require.NoError(t, err)
		assert.Equal(t, 1, delegate.calls)
	})

	t.Run("denies requester without cluster-wide permission", func(t *testing.T) {
		delegate := &fakeDelegate{}
		v := NewAuthorizer(clientAnswering(false, nil), "dynatrace", true).Wrap(delegate, "dynakubes")

		_, err := v.ValidateCreate(requestContext("namespace-admin"), nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cluster-wide permission is required")

		_, err = v.ValidateUpdate(requestContext("namespace-admin"), nil, nil)
		require.Error(t, err)
		assert.Zero(t, delegate.calls)
	})

	t.Run("allows requester with cluster-wide permission and asks without namespace", func(t *testing.T) {
		delegate := &fakeDelegate{}
		sar := &authorizationv1.SubjectAccessReview{}
		v := NewAuthorizer(clientAnswering(true, sar), "dynatrace", true).Wrap(delegate, "edgeconnects")

		warnings, err := v.ValidateUpdate(requestContext("cluster-admin"), nil, nil)

		require.NoError(t, err)
		assert.Equal(t, admission.Warnings{"delegated"}, warnings)
		assert.Equal(t, "cluster-admin", sar.Spec.User)
		assert.Equal(t, []string{"g"}, sar.Spec.Groups)
		assert.Equal(t, "update", sar.Spec.ResourceAttributes.Verb)
		assert.Equal(t, "dynatrace.com", sar.Spec.ResourceAttributes.Group)
		assert.Equal(t, "edgeconnects", sar.Spec.ResourceAttributes.Resource)
		assert.Empty(t, sar.Spec.ResourceAttributes.Namespace)
	})

	t.Run("exempts the operator service accounts of the operator namespace only", func(t *testing.T) {
		delegate := &fakeDelegate{}
		v := NewAuthorizer(clientAnswering(false, nil), "dynatrace", true).Wrap(delegate, "dynakubes")

		_, err := v.ValidateUpdate(requestContext("system:serviceaccount:dynatrace:dynatrace-operator"), nil, nil)
		require.NoError(t, err)

		_, err = v.ValidateUpdate(requestContext("system:serviceaccount:tenant:dynatrace-operator"), nil, nil)
		require.Error(t, err)
	})

	t.Run("fails closed without request in context", func(t *testing.T) {
		v := NewAuthorizer(clientAnswering(true, nil), "dynatrace", true).Wrap(&fakeDelegate{}, "dynakubes")

		_, err := v.ValidateCreate(context.Background(), nil)

		require.Error(t, err)
	})

	t.Run("fails closed if the review fails", func(t *testing.T) {
		clt := fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
			Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
				return errors.New("boom")
			},
		}).Build()
		v := NewAuthorizer(clt, "dynatrace", true).Wrap(&fakeDelegate{}, "dynakubes")

		_, err := v.ValidateCreate(requestContext("someone"), nil)

		require.Error(t, err)
	})

	t.Run("delete is not checked", func(t *testing.T) {
		delegate := &fakeDelegate{}
		v := NewAuthorizer(clientAnswering(false, nil), "dynatrace", true).Wrap(delegate, "dynakubes")

		_, err := v.ValidateDelete(requestContext("namespace-admin"), nil)

		require.NoError(t, err)
		assert.Equal(t, 1, delegate.calls)
	})
}
