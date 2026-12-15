// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package k8sdeployment

import (
	"context"

	"github.com/pkg/errors"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func IsRolloutComplete(deploy *appsv1.Deployment) bool {
	return deploy != nil && deploy.Spec.Replicas != nil &&
		// Controller did not apply changes yet
		deploy.Generation == deploy.Status.ObservedGeneration &&
		// New replicas pending update
		deploy.Status.UpdatedReplicas == *deploy.Spec.Replicas &&
		// Old replicas pending termination
		deploy.Status.Replicas == deploy.Status.UpdatedReplicas &&
		// Wait for replicas to be available
		deploy.Status.AvailableReplicas == deploy.Status.UpdatedReplicas &&
		// Old replicas still terminating
		ptr.Deref(deploy.Status.TerminatingReplicas, 0) == 0
}

// GetDeployment returns the Deployment object who is the owner of this pod.
// not doable using generics
func GetDeployment(c client.Client, podName, namespace string) (*appsv1.Deployment, error) {
	var pod corev1.Pod

	err := c.Get(context.TODO(), client.ObjectKey{Name: podName, Namespace: namespace}, &pod)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	rsOwner := metav1.GetControllerOf(&pod)
	if rsOwner == nil {
		return nil, errors.Errorf("no controller found for Pod: %s", pod.Name)
	} else if rsOwner.Kind != "ReplicaSet" {
		return nil, errors.Errorf("unexpected controller found for Pod: %s, kind: %s", pod.Name, rsOwner.Kind)
	}

	var rs appsv1.ReplicaSet
	if err := c.Get(context.TODO(), client.ObjectKey{Name: rsOwner.Name, Namespace: namespace}, &rs); err != nil {
		return nil, errors.WithStack(err)
	}

	dOwner := metav1.GetControllerOf(&rs)
	if dOwner == nil {
		return nil, errors.Errorf("no controller found for ReplicaSet: %s", rs.Name)
	} else if dOwner.Kind != "Deployment" {
		return nil, errors.Errorf("unexpected controller found for ReplicaSet: %s, kind: %s", pod.Name, dOwner.Kind)
	}

	var d appsv1.Deployment
	if err := c.Get(context.TODO(), client.ObjectKey{Name: dOwner.Name, Namespace: namespace}, &d); err != nil {
		return nil, errors.WithStack(err)
	}

	return &d, nil
}

func ResolveAndSetReplicas(ctx context.Context, r client.Reader, d *appsv1.Deployment, defaultReplicas *int32) error {
	replicas, err := ResolveReplicas(ctx, r, client.ObjectKeyFromObject(d), defaultReplicas)
	if err != nil {
		return err
	}

	d.Spec.Replicas = new(replicas)

	return nil
}

func ResolveReplicas(ctx context.Context, r client.Reader, key client.ObjectKey, defaultReplicas *int32) (int32, error) {
	if defaultReplicas != nil {
		return *defaultReplicas, nil
	}

	d := &appsv1.Deployment{}
	if err := r.Get(ctx, key, d); err != nil {
		if k8serrors.IsNotFound(err) {
			return 1, nil
		}

		return 0, err
	}

	return ptr.Deref(d.Spec.Replicas, 1), nil
}
