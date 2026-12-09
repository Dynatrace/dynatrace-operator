// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package injection

import (
	"fmt"

	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/injection/namespace/bootstrapperconfig"
	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8scontainer"
	"github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/annotations"
	"github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/events"
	dtwebhook "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator"
	"github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator/imagepullsecret"
	"github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator/metadata"
	"github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/secrets"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type Handler struct {
	recorder    events.EventRecorder
	metaMutator dtwebhook.Mutator
	oaMutator   dtwebhook.Mutator

	kubeClient client.Client
	apiReader  client.Reader

	webhookPodImage string
	isOpenShift     bool
}

func New( //nolint:revive
	kubeClient client.Client,
	apiReader client.Reader,
	recorder events.EventRecorder,
	webhookPodImage string,
	isOpenShift bool,
	metaMutator,
	oaMutator dtwebhook.Mutator,
) *Handler {
	return &Handler{
		kubeClient:      kubeClient,
		apiReader:       apiReader,
		recorder:        recorder,
		webhookPodImage: webhookPodImage,
		isOpenShift:     isOpenShift,
		metaMutator:     metaMutator,
		oaMutator:       oaMutator,
	}
}

func (h *Handler) Handle(mutationRequest *dtwebhook.MutationRequest) error {
	ctx, log := logd.NewFromContext(mutationRequest.Context, "injection")
	mutationRequest.Context = ctx
	dk := mutationRequest.DynaKube

	if !dk.OneAgent().IsAppInjectionNeeded() && !dk.MetadataEnrichment().IsEnabled() {
		log.Debug("bootstrapper injection disabled", "podName", mutationRequest.PodName(), "namespace", mutationRequest.Namespace.Name)

		return nil
	}

	if !h.metaMutator.IsEnabled(ctx, mutationRequest.BaseRequest) && !h.oaMutator.IsEnabled(ctx, mutationRequest.BaseRequest) {
		log.Debug("no mutator enabled for pod", "podName", mutationRequest.PodName(), "namespace", mutationRequest.Namespace.Name)
		annotations.SetNotInjected(
			mutationRequest,
			dtwebhook.AnnotationDynatraceInjected,
			dtwebhook.AnnotationDynatraceReason,
			NoMutationNeededReason,
		)

		return nil
	}

	if installContainer := k8scontainer.FindInitInPodSpec(&mutationRequest.Pod.Spec, dtwebhook.InstallContainerName); installContainer != nil {
		mutationRequest.InstallContainer = installContainer
		h.handlePodReinvocation(mutationRequest)

		return nil
	}

	if !h.isInputSecretPresent(mutationRequest, bootstrapperconfig.GetSourceConfigSecretName(dk.Name), consts.BootstrapperInitSecretName) {
		return nil
	}

	if h.oaMutator.IsEnabled(ctx, mutationRequest.BaseRequest) && (dk.ActiveGate().HasCaCertForOA() || dk.Spec.TrustedCAs != "") {
		if !h.isInputSecretPresent(mutationRequest, bootstrapperconfig.GetSourceCertsSecretName(dk.Name), consts.BootstrapperInitCertsSecretName) {
			return nil
		}
	}

	if dk.FF().IsPullSecretReplicationEnabled() && !h.isInputSecretPresent(mutationRequest, bootstrapperconfig.GetSourcePullSecretName(dk.Name), consts.BootstrapperPullSecretName) {
		return nil
	}

	if err := h.handlePodMutation(mutationRequest); err != nil {
		return err
	}

	annotations.SetInjected(
		mutationRequest,
		dtwebhook.AnnotationDynatraceInjected,
		dtwebhook.AnnotationDynatraceReason,
	)

	log.Info("injection finished for pod", "podName", mutationRequest.PodName(), "namespace", mutationRequest.Namespace.Name)

	return nil
}

func (h *Handler) handlePodMutation(mutationRequest *dtwebhook.MutationRequest) error {
	imagepullsecret.Add(mutationRequest.BaseRequest)

	mutationRequest.InstallContainer = h.createInitContainerBase(mutationRequest.Context, mutationRequest.Pod, mutationRequest.DynaKube)

	err := h.metaMutator.Mutate(mutationRequest)
	if err != nil {
		return err
	}

	if h.oaMutator.IsEnabled(mutationRequest.Context, mutationRequest.BaseRequest) {
		err := h.oaMutator.Mutate(mutationRequest)
		if err != nil {
			return err
		}
	}

	if err := addInitContainerToPod(mutationRequest.Context, mutationRequest.Pod, mutationRequest.InstallContainer); err != nil {
		return err
	}

	events.SendPodInjectEvent(h.recorder, mutationRequest.DynaKube, mutationRequest.Pod)

	return nil
}

func (h *Handler) handlePodReinvocation(mutationRequest *dtwebhook.MutationRequest) {
	log := logd.FromContext(mutationRequest.Context)
	log.Debug("Dynatrace init-container already present, skipping mutation, doing reinvocation", "containerName", dtwebhook.InstallContainerName)

	updated, err := metadata.AddContainerAttributes(mutationRequest.BaseRequest, mutationRequest.InstallContainer)
	if err != nil {
		log.Error(err, "failed to update container-attributes on the init container during reinvoke")

		return
	}

	if (h.oaMutator.IsEnabled(mutationRequest.Context, mutationRequest.BaseRequest) && h.oaMutator.Reinvoke(mutationRequest.Context, mutationRequest.ToReinvocationRequest())) || updated {
		log.Info("reinvocation policy applied", "podName", mutationRequest.PodName())
		events.SendPodUpdateEvent(h.recorder, mutationRequest.DynaKube, mutationRequest.Pod)

		return
	}

	log.Info("no change, all containers already injected", "podName", mutationRequest.PodName())
}

func (h *Handler) isInputSecretPresent(mutationRequest *dtwebhook.MutationRequest, sourceSecretName, targetSecretName string) bool {
	log := logd.FromContext(mutationRequest.Context)

	err := secrets.EnsureReplicated(mutationRequest, h.kubeClient, h.apiReader, sourceSecretName, targetSecretName, log)
	if k8serrors.IsNotFound(err) {
		log.Info(fmt.Sprintf("unable to copy source of %s as it is not available, injection not possible", sourceSecretName), "pod", mutationRequest.PodName())

		annotations.SetNotInjected(
			mutationRequest,
			dtwebhook.AnnotationDynatraceInjected,
			dtwebhook.AnnotationDynatraceReason,
			NoBootstrapperConfigReason,
		)

		return false
	}

	if err != nil {
		log.Error(err, fmt.Sprintf("unable to verify, if %s is available, injection not possible", sourceSecretName))

		annotations.SetNotInjected(
			mutationRequest,
			dtwebhook.AnnotationDynatraceInjected,
			dtwebhook.AnnotationDynatraceReason,
			NoBootstrapperConfigReason,
		)

		return false
	}

	return true
}
