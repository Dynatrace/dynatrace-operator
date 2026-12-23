// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package events

import (
	"cmp"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/events"
)

const (
	InjectEvent          = "Inject"
	UpdatePodEvent       = "UpdatePod"
	MissingDynakubeEvent = "MissingDynakube"
)

// EventRecorder is a type alias to not have to import both tools/events and this package.
type EventRecorder = events.EventRecorder

func SendPodInjectEvent(recorder events.EventRecorder, dk *dynakube.DynaKube, pod *corev1.Pod) {
	recorder.Eventf(
		dk,
		pod,
		corev1.EventTypeNormal,
		InjectEvent,
		"Injected",
		"Injecting configuration into pod %s in namespace %s",
		cmp.Or(pod.Name, pod.GenerateName),
		pod.Namespace,
	)
}

func SendPodUpdateEvent(recorder events.EventRecorder, dk *dynakube.DynaKube, pod *corev1.Pod) {
	recorder.Eventf(
		dk,
		pod,
		corev1.EventTypeNormal,
		UpdatePodEvent,
		"Updated",
		"Updating configuration into pod %s in namespace %s",
		cmp.Or(pod.Name, pod.GenerateName),
		pod.Namespace,
	)
}

func SendMissingDynaKubeEvent(recorder events.EventRecorder, namespaceName, dynakubeName string) {
	recorder.Eventf(
		&dynakube.DynaKube{Name: dynakubeName, Namespace: namespaceName},
		nil, // no related obj
		corev1.EventTypeWarning,
		MissingDynakubeEvent,
		"Validated",
		"Namespace '%s' is assigned to DynaKube instance '%s' but this instance doesn't exist",
		namespaceName,
		dynakubeName,
	)
}
