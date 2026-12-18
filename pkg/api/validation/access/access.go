// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

// Package access restricts who may create or update the Dynatrace custom resources.
//
// OLM v0 aggregates the permissions for the CRDs of an installed operator into the namespace admin and edit roles.
// Reconciling those custom resources makes the operator act with its own privileges (privileged workloads, Secrets),
// so a namespace admin could escalate beyond their namespace. The check in this package requires the requester to hold
// the permission cluster-wide, which role aggregation never grants.
// See https://access.redhat.com/kb/7151301 and https://access.redhat.com/kb/7151302
package access

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

const (
	// RequireClusterAccessEnv enables the check when set to "true".
	RequireClusterAccessEnv = "DT_WEBHOOK_REQUIRE_CLUSTER_ACCESS"

	apiGroup = "dynatrace.com"
)

// exemptServiceAccounts are the operator's own service accounts (in the operator namespace) that write the custom resources.
var exemptServiceAccounts = []string{
	"dynatrace-operator",
	"dynatrace-crd-storage-migration",
}

type Authorizer struct {
	client      client.Client
	exemptUsers map[string]struct{}
	enabled     bool
}

func NewAuthorizer(clt client.Client, operatorNamespace string, enabled bool) *Authorizer {
	exempt := make(map[string]struct{}, len(exemptServiceAccounts))
	for _, sa := range exemptServiceAccounts {
		exempt[fmt.Sprintf("system:serviceaccount:%s:%s", operatorNamespace, sa)] = struct{}{}
	}

	return &Authorizer{client: clt, exemptUsers: exempt, enabled: enabled}
}

// NewAuthorizerFromEnv creates an Authorizer for the operator namespace the webhook runs in. It is enabled by RequireClusterAccessEnv.
func NewAuthorizerFromEnv(clt client.Client) *Authorizer {
	return NewAuthorizer(clt, k8senv.DefaultNamespace(), os.Getenv(RequireClusterAccessEnv) == "true")
}

// Wrap returns a validator that first checks the access of the requester to the given resource (plural, e.g. "dynakubes"), then delegates.
func (a *Authorizer) Wrap(delegate admission.Validator[runtime.Object], resource string) admission.Validator[runtime.Object] {
	return &validator{authorizer: a, delegate: delegate, resource: resource}
}

type validator struct {
	authorizer *Authorizer
	delegate   admission.Validator[runtime.Object]
	resource   string
}

func (v *validator) ValidateCreate(ctx context.Context, obj runtime.Object) (admission.Warnings, error) {
	if err := v.authorizer.check(ctx, "create", v.resource); err != nil {
		return nil, err
	}

	return v.delegate.ValidateCreate(ctx, obj)
}

func (v *validator) ValidateUpdate(ctx context.Context, oldObj, newObj runtime.Object) (admission.Warnings, error) {
	if err := v.authorizer.check(ctx, "update", v.resource); err != nil {
		return nil, err
	}

	return v.delegate.ValidateUpdate(ctx, oldObj, newObj)
}

func (v *validator) ValidateDelete(ctx context.Context, obj runtime.Object) (admission.Warnings, error) {
	return v.delegate.ValidateDelete(ctx, obj)
}

func (a *Authorizer) check(ctx context.Context, verb, resource string) error {
	if !a.enabled {
		return nil
	}

	req, err := admission.RequestFromContext(ctx)
	if err != nil {
		// fail closed, the identity of the requester is unknown
		return fmt.Errorf("unable to determine the requester of the %s %s request: %w", verb, resource, err)
	}

	user := req.UserInfo
	if _, ok := a.exemptUsers[user.Username]; ok {
		return nil
	}

	sar := &authorizationv1.SubjectAccessReview{
		Spec: authorizationv1.SubjectAccessReviewSpec{
			User:   user.Username,
			UID:    user.UID,
			Groups: user.Groups,
			Extra:  convertExtra(user.Extra),
			// No namespace is set on purpose: only a cluster-wide grant is accepted.
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Verb:     verb,
				Group:    apiGroup,
				Resource: resource,
			},
		},
	}

	err = a.client.Create(ctx, sar)
	if err != nil {
		return fmt.Errorf("unable to check the permissions of %q: %w", user.Username, err)
	}

	if !sar.Status.Allowed {
		logd.FromContext(ctx).Info("denied request, cluster-wide permission is missing", "user", user.Username, "verb", verb, "resource", resource)

		return fmt.Errorf("user %q is not allowed to %s %s.%s: cluster-wide permission is required, "+
			"for example by binding the ClusterRole dynatrace-%s-manage with a ClusterRoleBinding",
			user.Username, verb, resource, apiGroup, resource)
	}

	return nil
}

func convertExtra(extra map[string]authenticationv1.ExtraValue) map[string]authorizationv1.ExtraValue {
	if len(extra) == 0 {
		return nil
	}

	converted := make(map[string]authorizationv1.ExtraValue, len(extra))
	for key, values := range extra {
		converted[strings.ToLower(key)] = authorizationv1.ExtraValue(values)
	}

	return converted
}
