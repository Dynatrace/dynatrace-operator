// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package oneagent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8smount"
	maputils "github.com/Dynatrace/dynatrace-operator/pkg/util/map"
	dtwebhook "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator"
	"github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator/imagepullsecret"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/utils/ptr"
)

const (
	CSIVolumeType       = "csi"
	EphemeralVolumeType = "ephemeral"
	ImageVolumeType     = "image"
)

type invalidInstallPathError struct {
	InstallPath string
}

func (err invalidInstallPathError) Error() string {
	return fmt.Sprintf("the installPath (%s) must be clean, absolute and without whitespace and separators like ,:", err.InstallPath)
}

type Mutator struct{}

func NewMutator() dtwebhook.Mutator {
	return &Mutator{}
}

func isCSIVolume(mutationRequest *dtwebhook.BaseRequest) bool {
	defaultVolumeType := EphemeralVolumeType
	if mutationRequest.DynaKube.OneAgent().IsCSIAvailable() {
		defaultVolumeType = CSIVolumeType
	}

	if mutationRequest.DynaKube.OneAgent().GetCodeModulesImage() != "" {
		return maputils.GetField(mutationRequest.Pod.Annotations, AnnotationVolumeType, defaultVolumeType) == CSIVolumeType
	}

	return defaultVolumeType == CSIVolumeType
}

func isImageVolume(mutationRequest *dtwebhook.BaseRequest) bool {
	defaultVolumeType := EphemeralVolumeType

	if mutationRequest.DynaKube.FF().IsCodeModuleImageVolume() {
		defaultVolumeType = ImageVolumeType
	}

	if mutationRequest.DynaKube.OneAgent().GetCodeModulesImage() != "" {
		return maputils.GetField(mutationRequest.Pod.Annotations, AnnotationVolumeType, defaultVolumeType) == ImageVolumeType
	}

	return defaultVolumeType == ImageVolumeType
}

func IsEnabled(request *dtwebhook.BaseRequest) bool {
	enabledOnPod := maputils.GetFieldBool(request.Pod.Annotations, AnnotationInject, request.DynaKube.FF().IsAutomaticInjection())
	enabledOnDynakube := request.DynaKube.OneAgent().GetNamespaceSelector() != nil

	matchesNamespaceSelector := true // if no namespace selector is configured, we just pass set this to true

	if request.DynaKube.OneAgent().GetNamespaceSelector().Size() > 0 {
		selector, _ := metav1.LabelSelectorAsSelector(request.DynaKube.OneAgent().GetNamespaceSelector())

		matchesNamespaceSelector = selector.Matches(labels.Set(request.Namespace.Labels))
	}

	return matchesNamespaceSelector && enabledOnPod && enabledOnDynakube
}

func (mut *Mutator) IsEnabled(_ context.Context, request *dtwebhook.BaseRequest) bool {
	return IsEnabled(request)
}

func (mut *Mutator) IsInjected(_ context.Context, request *dtwebhook.BaseRequest) bool {
	return maputils.GetFieldBool(request.Pod.Annotations, AnnotationInjected, false)
}

func validateInstallPath(installPath string) error {
	if !filepath.IsAbs(installPath) ||
		installPath == string(os.PathSeparator) ||
		strings.ContainsFunc(installPath, unicode.IsSpace) ||
		strings.ContainsAny(installPath, "\x00,:") ||
		filepath.Clean(installPath) != installPath {
		return dtwebhook.MutatorError{
			Err:      invalidInstallPathError{installPath},
			Annotate: setNotInjectedAnnotationFunc(InvalidInstallPathReason),
		}
	}

	return nil
}

func (mut *Mutator) Mutate(request *dtwebhook.MutationRequest) error {
	_, log := logd.NewFromContext(request.Context, "oneagent")

	imagepullsecret.Add(request.BaseRequest)

	installPath := maputils.GetField(request.Pod.Annotations, AnnotationInstallPath, DefaultInstallPath)

	if err := validateInstallPath(installPath); err != nil {
		return err
	}

	err := mutateInitContainer(request, installPath)
	if err != nil {
		return err
	}

	// not checking the returned bool, as getting a `false` value shouldn't happen
	// the caller of mutate already checks if it needs to be mutated
	_ = mutateUserContainers(request.BaseRequest, installPath, log)
	setInjectedAnnotation(request.Pod)

	return nil
}

func (mut *Mutator) Reinvoke(ctx context.Context, request *dtwebhook.ReinvocationRequest) bool {
	_, log := logd.NewFromContext(ctx, "oneagent")

	installPath := maputils.GetField(request.Pod.Annotations, AnnotationInstallPath, DefaultInstallPath)
	if err := validateInstallPath(installPath); err != nil {
		return false
	}

	return mutateUserContainers(request.BaseRequest, installPath, log)
}

func containerIsInjected(container corev1.Container, _ *dtwebhook.BaseRequest) bool {
	return k8smount.Contains(container.VolumeMounts, BinVolumeName)
}

func mutateUserContainers(request *dtwebhook.BaseRequest, installPath string, log logd.Logger) bool {
	isImageVolumeEnabled := isImageVolume(request)
	log.Info("install path", "installPath", installPath, "isImageVolume", isImageVolumeEnabled)

	newContainers := request.NewContainers(containerIsInjected)
	for _, container := range newContainers {
		log.Info("adding OneAgent to container", "name", container.Name)
		addVolumeMounts(container, installPath, isImageVolumeEnabled)
		addOneAgentEnvsToContainer(request.DynaKube, container, request.Namespace, installPath, ptr.Deref(request.Pod.Spec.RuntimeClassName, ""))
	}

	return len(newContainers) > 0
}

func addOneAgentEnvsToContainer(dk *dynakube.DynaKube, container *corev1.Container, namespace *corev1.Namespace, installPath string, runtimeClassName string) {
	addDeploymentMetadataEnv(container, dk)
	addPreloadEnv(container, installPath)
	addDTStorageEnv(container)

	if dk.Spec.NetworkZone != "" {
		addNetworkZoneEnv(container, dk.Spec.NetworkZone)
	}

	if dk.FF().IsLabelVersionDetection() {
		addVersionDetectionEnvs(container, namespace)
	}

	if runtimeClassName != "" {
		addPodRuntimeClassEnv(container, runtimeClassName)
	}
}

func setInjectedAnnotation(pod *corev1.Pod) {
	if pod.Annotations == nil {
		pod.Annotations = make(map[string]string)
	}

	pod.Annotations[AnnotationInjected] = "true"
	delete(pod.Annotations, AnnotationReason)
}

func setNotInjectedAnnotationFunc(reason string) func(*corev1.Pod) {
	return func(pod *corev1.Pod) {
		if pod.Annotations == nil {
			pod.Annotations = make(map[string]string)
		}

		pod.Annotations[AnnotationInjected] = "false"
		pod.Annotations[AnnotationReason] = reason
	}
}
