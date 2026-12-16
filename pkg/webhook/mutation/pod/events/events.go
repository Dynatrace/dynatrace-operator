// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package events

import (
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

func getName(pod *corev1.Pod) string {
	if pod.GenerateName != "" {
		return pod.GenerateName
	} else {
		return pod.Name
	}
}

func SendPodInjectEvent(recorder events.EventRecorder, dk *dynakube.DynaKube, pod *corev1.Pod) {
	recorder.Eventf(
		dk,
		pod,
		corev1.EventTypeNormal,
		InjectEvent,
		"Injecting",
		"Injecting configuration into pod %s in namespace %s",
		getName(pod),
		pod.Namespace,
	)
}

func SendPodUpdateEvent(recorder events.EventRecorder, dk *dynakube.DynaKube, pod *corev1.Pod) {
	recorder.Eventf(
		dk,
		pod,
		corev1.EventTypeNormal,
		UpdatePodEvent,
		"Updating",
		"Updating configuration into pod %s in namespace %s",
		getName(pod),
		pod.Namespace,
	)
}

func SendMissingDynaKubeEvent(recorder events.EventRecorder, namespaceName, dynakubeName string) {
	recorder.Eventf(
		&dynakube.DynaKube{Name: dynakubeName, Namespace: namespaceName},
		nil, // no related obj
		corev1.EventTypeWarning,
		MissingDynakubeEvent,
		"Validating",
		"Namespace '%s' is assigned to DynaKube instance '%s' but this instance doesn't exist",
		namespaceName,
		dynakubeName,
	)
}
