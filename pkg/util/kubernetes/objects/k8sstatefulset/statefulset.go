// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package k8sstatefulset

import (
	"context"
	"errors"

	appsv1 "k8s.io/api/apps/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var ErrRolloutInProgress = errors.New("statefulset rollout in progress")

func IsRolloutComplete(sts *appsv1.StatefulSet) bool {
	if sts == nil {
		return false
	}

	var partition int32
	if sts.Spec.UpdateStrategy.Type == appsv1.RollingUpdateStatefulSetStrategyType && sts.Spec.UpdateStrategy.RollingUpdate != nil {
		partition = ptr.Deref(sts.Spec.UpdateStrategy.RollingUpdate.Partition, 0)
	}

	// Pod revision was not applied yet
	if partition == 0 && sts.Status.UpdateRevision != sts.Status.CurrentRevision {
		return false
	}

	return sts.Spec.Replicas != nil &&
		// Controller did not apply changes yet
		sts.Generation == sts.Status.ObservedGeneration &&
		// Pending pod readiness
		sts.Status.ReadyReplicas == *sts.Spec.Replicas &&
		// Pending partitioned rollout
		*sts.Spec.Replicas-partition <= sts.Status.UpdatedReplicas
}

func ResolveAndSetReplicas(ctx context.Context, r client.Reader, ss *appsv1.StatefulSet, defaultReplicas *int32) error {
	replicas, err := ResolveReplicas(ctx, r, client.ObjectKeyFromObject(ss), defaultReplicas)
	if err != nil {
		return err
	}

	ss.Spec.Replicas = new(replicas)

	return nil
}

func ResolveReplicas(ctx context.Context, r client.Reader, key client.ObjectKey, defaultReplicas *int32) (int32, error) {
	if defaultReplicas != nil {
		return *defaultReplicas, nil
	}

	ss := &appsv1.StatefulSet{}
	if err := r.Get(ctx, key, ss); err != nil {
		if k8serrors.IsNotFound(err) {
			return 1, nil
		}

		return 0, err
	}

	return ptr.Deref(ss.Spec.Replicas, 1), nil
}
