// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package dynakube

import (
	"context"
	goerrors "errors"
	"os"
	"strings"
	"time"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	dynatracestatus "github.com/Dynatrace/dynatrace-operator/pkg/api/status"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/core"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/image"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/settings"
	tokenclient "github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/token"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/activegate"
	oaconnectioninfo "github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/connectioninfo/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/deploymentmetadata"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/extension"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/injection"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/istio"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/k8sentity"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/kspm"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/kubemon"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/logmonitoring"
	logmondaemonset "github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/logmonitoring/daemonset"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/networkzone"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/otelc"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/proxy"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/selfmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/token"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"
	"github.com/Dynatrace/dynatrace-operator/pkg/injection/namespace/mapper"
	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/dttoken"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/hasher"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sconditions"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8scrd"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8sevent"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/system"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/tenant/optionalscope"
	"github.com/pkg/errors"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const (
	fastRequeueInterval = 1 * time.Minute

	controllerName = "dynakube-controller"

	conditionTypeAPITokenSettingsRead   = "ApiTokenSettingsRead"
	conditionTypeAPITokenSettingsWrite  = "ApiTokenSettingsWrite"
	conditionTypeAPITokenOptionalScopes = "ApiTokenOptionalScopes"
)

func Add(mgr manager.Manager, _ string) error {
	ctx := context.Background()

	kubeSysUID, err := system.GetUID(ctx, mgr.GetAPIReader())
	if err != nil {
		return errors.WithStack(err)
	}

	return NewController(mgr, string(kubeSysUID), k8senv.GetDefaultRequeueAfter(ctx)).SetupWithManager(mgr)
}

func NewController(mgr manager.Manager, clusterID string, defaultRequeueAfter time.Duration) *Controller {
	controller := NewDynaKubeController(
		mgr.GetClient(),
		mgr.GetAPIReader(),
		mgr.GetEventRecorder(controllerName),
		mgr.GetConfig(),
		clusterID,
	)
	controller.defaultRequeueAfter = defaultRequeueAfter
	controller.requeueAfter = defaultRequeueAfter

	return controller
}

func NewDynaKubeController(kubeClient client.Client, apiReader client.Reader, eventRecorder events.EventRecorder, config *rest.Config, clusterID string) *Controller {
	return &Controller{
		client:            kubeClient,
		apiReader:         apiReader,
		eventRecorder:     eventRecorder,
		config:            config,
		operatorNamespace: os.Getenv(k8senv.PodNamespace),
		clusterID:         clusterID,
		dtClientFactory:   dynatrace.NewClientFromDynakube,

		networkZoneReconciler:        &networkzone.Reconciler{},
		extensionReconciler:          extension.NewReconciler(kubeClient, apiReader),
		kspmReconciler:               kspm.NewReconciler(kubeClient, apiReader),
		kubemonReconciler:            kubemon.NewReconciler(kubeClient),
		k8sEntityReconciler:          k8sentity.NewReconciler(),
		oTelColReconciler:            otelc.NewReconciler(kubeClient, apiReader),
		selfMonitoringReconciler:     selfmonitoring.NewReconciler(kubeClient, apiReader, os.Getenv(k8senv.PodNamespace)),
		proxyReconciler:              proxy.NewReconciler(kubeClient, apiReader),
		deploymentMetadataReconciler: deploymentmetadata.NewReconciler(kubeClient, apiReader, clusterID),
		istioReconciler:              istio.NewReconciler(kubeClient, apiReader),
		logMonitoringReconciler:      logmonitoring.NewReconciler(kubeClient, apiReader),
		oneAgentReconciler:           oneagent.NewReconciler(kubeClient, apiReader, clusterID),
		activeGateReconciler:         activegate.NewReconciler(kubeClient, apiReader),
		injectionReconciler:          injection.NewReconciler(kubeClient, apiReader),
	}
}

func (controller *Controller) SetupWithManager(mgr ctrl.Manager) error {
	builder := ctrl.NewControllerManagedBy(mgr).
		For(&dynakube.DynaKube{}).
		Named(controllerName).
		Owns(&appsv1.StatefulSet{}).
		Owns(&appsv1.DaemonSet{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.ConfigMap{}).
		Owns(&corev1.Secret{}).
		Owns(&corev1.Service{})

	// Istio related resources are not registered as owned,
	// because we can't be sure that they are present at Operator startup,
	// istio could be installed later, or uninstalled while the Operator is present.
	// this is unlikely, but we spam the logs if it happens and restarted would be needed.
	// It is not worth the risk.
	// Owns(&istiov1beta1.ServiceEntry{}).
	// Owns(&istiov1beta1.VirtualService{}).

	return tls.WatchCA(builder, controller.operatorNamespace, controller.mapCAChange).
		Complete(controller)
}

// mapCAChange maps a change of the operator root CA to the DynaKubes that have to be reconciled because of it.
func (controller *Controller) mapCAChange(ctx context.Context, _ client.Object) []reconcile.Request {
	dkList := &dynakube.DynaKubeList{}

	err := controller.client.List(ctx, dkList)
	if err != nil {
		logd.FromContext(ctx).Error(err, "failed to list DynaKubes after the operator root CA changed")

		return nil
	}

	requests := make([]reconcile.Request, 0, len(dkList.Items))

	for _, dk := range dkList.Items {
		// TODO: only trigger the DynaKubes that have spec.tls enabled, once the field exists (ICP-11033)
		requests = append(requests, reconcile.Request{Name: dk.Name, Namespace: dk.Namespace})
	}

	return requests
}

type istioReconciler interface {
	ReconcileAPIURL(ctx context.Context, dk *dynakube.DynaKube) error
}

type dynakubeReconciler interface {
	Reconcile(ctx context.Context, dk *dynakube.DynaKube) error
}

type extensionReconciler interface {
	Reconcile(ctx context.Context, imageClient image.Client, dk *dynakube.DynaKube) error
}

type oTelColReconciler interface {
	Reconcile(ctx context.Context, imageClient image.Client, dk *dynakube.DynaKube) error
}

// dtSettingReconciler is a reconciler that uses the Dynatrace's Settings API during its reconcile.
type dtSettingReconciler interface {
	Reconcile(ctx context.Context, dtClient settings.Client, dk *dynakube.DynaKube) error
}

type logMonitoringReconciler interface {
	Reconcile(ctx context.Context, dtClient *dynatrace.Client, dk *dynakube.DynaKube) error
}

type oneAgentReconciler interface {
	Reconcile(ctx context.Context, dk *dynakube.DynaKube, dtClient *dynatrace.Client, tokens token.Tokens) error
}

type activeGateReconciler interface {
	Reconcile(ctx context.Context, dk *dynakube.DynaKube, dtClient *dynatrace.Client, tokens token.Tokens) error
}

type kspmReconciler interface {
	Reconcile(ctx context.Context, dtClient *dynatrace.Client, dk *dynakube.DynaKube) error
}

type injectionReconciler interface {
	Reconcile(ctx context.Context, dtClient *dynatrace.Client, dk *dynakube.DynaKube) error
}

type kubemonReconciler interface {
	Reconcile(ctx context.Context, dk *dynakube.DynaKube, dtClient *dynatrace.Client, tokens token.Tokens) error
}

// Controller reconciles a DynaKube object
type Controller struct {
	// This client, initialized using mgr.client() above, is a split client
	// that reads objects from the cache and writes to the api-server
	client        client.Client
	apiReader     client.Reader
	eventRecorder events.EventRecorder

	networkZoneReconciler        dtSettingReconciler
	extensionReconciler          extensionReconciler
	k8sEntityReconciler          dtSettingReconciler
	kspmReconciler               kspmReconciler
	kubemonReconciler            kubemonReconciler
	oTelColReconciler            oTelColReconciler
	selfMonitoringReconciler     oTelColReconciler
	proxyReconciler              dynakubeReconciler
	deploymentMetadataReconciler dynakubeReconciler
	istioReconciler              istioReconciler
	logMonitoringReconciler      logMonitoringReconciler
	oneAgentReconciler           oneAgentReconciler
	activeGateReconciler         activeGateReconciler
	injectionReconciler          injectionReconciler

	config *rest.Config

	tokens            token.Tokens
	operatorNamespace string
	clusterID         string

	defaultRequeueAfter time.Duration
	requeueAfter        time.Duration

	dtClientFactory dynatrace.ClientFactory
}

// Reconcile reads that state of the cluster for a DynaKube object and makes changes based on the state read
// and what is in the DynaKube.Spec
// a Pod as an example
// Note:
// The Controller will requeue the request to be processed again if the returned error is non-nil or
// Result.Requeue is true, otherwise upon completion it will remove the work from the queue.
func (controller *Controller) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	ctx, log := logd.NewFromContext(ctx, "dynakube")
	log.Info("reconciling DynaKube")

	dk, err := controller.getDynakubeOrCleanup(ctx, request.Name, request.Namespace)
	if err != nil {
		return reconcile.Result{}, err
	} else if dk == nil {
		log.Info("reconciling DynaKube finished, no dynakube available", "result", "empty")

		return reconcile.Result{}, nil
	}

	isCrdLatestVersion, err := k8scrd.IsLatestVersion(ctx, controller.apiReader, k8scrd.DynaKubeName)
	if err != nil {
		return reconcile.Result{}, err
	}

	if !isCrdLatestVersion {
		log.Debug("sending k8s event about CRD version mismatch")
		k8sevent.SendCRDVersionMismatch(controller.eventRecorder, dk)
	}

	controller.requeueAfter = controller.defaultRequeueAfter
	oldStatus := *dk.Status.DeepCopy()
	err = controller.reconcileDynaKube(ctx, dk)
	result, err := controller.handleError(ctx, dk, err, oldStatus)

	return result, err
}

func (controller *Controller) getDynakubeOrCleanup(ctx context.Context, dkName, dkNamespace string) (*dynakube.DynaKube, error) {
	dk := &dynakube.DynaKube{
		Name:      dkName,
		Namespace: dkNamespace,
	}

	err := controller.apiReader.Get(ctx, client.ObjectKey{Name: dk.Name, Namespace: dk.Namespace}, dk)
	if k8serrors.IsNotFound(err) {
		namespaces, err := mapper.GetNamespacesForDynakube(ctx, controller.apiReader, dkName)
		if err != nil {
			return nil, errors.WithMessagef(err, "failed to list namespaces for dynakube %s", dkName)
		}

		return nil, controller.createDynakubeMapper(ctx, dk).UnmapFromDynaKube(namespaces)
	} else if err != nil {
		return nil, errors.WithStack(err)
	}

	return dk, nil
}

func (controller *Controller) handleError(
	ctx context.Context,
	dk *dynakube.DynaKube,
	reconcileErr error,
	oldStatus dynakube.DynaKubeStatus,
) (reconcile.Result, error) {
	log := logd.FromContext(ctx)

	switch {
	case core.IsUnreachable(reconcileErr):
		log.Info("the Dynatrace API server is unavailable or request limit reached! trying again in one minute",
			"errorMessage", reconcileErr.Error())
		// should we set the phase to error ?
		return reconcile.Result{RequeueAfter: fastRequeueInterval}, nil

	case reconcileErr != nil:
		dk.Status.SetPhase(dynatracestatus.Error)

	default:
		dk.Status.SetPhase(controller.determineDynaKubePhase(ctx, dk))
	}

	isStatusDifferent, hashErr := hasher.IsDifferent(oldStatus, dk.Status)
	if hashErr != nil {
		reconcileErr = goerrors.Join(
			reconcileErr,
			errors.WithMessagef(hashErr, "failed to generate a hash for the DynaKube's status %s/%s", dk.Namespace, dk.Name),
		)
	} else if isStatusDifferent {
		log.Info("status changed, updating the DynaKube")

		if updateErr := dk.UpdateStatus(ctx, controller.client); updateErr != nil {
			reconcileErr = goerrors.Join(
				reconcileErr,
				errors.WithMessagef(updateErr, "failed to update the DynaKube's status %s/%s", dk.Namespace, dk.Name),
			)
		}
	}

	// needed so you don't see warning logs such as: "Warning: Reconciler returned both a non-zero result and a non-nil error. The result will always be ignored if the error is non-nil and the non-nil error causes requeuing with exponential backoff"
	if reconcileErr != nil {
		return reconcile.Result{}, reconcileErr
	}

	log.Info("finished DynaKube reconcile", "requeueAfter", controller.requeueAfter.String())

	return reconcile.Result{RequeueAfter: controller.requeueAfter}, nil
}

func (controller *Controller) setRequeueAfterIfNewIsShorter(requeueAfter time.Duration) {
	if controller.requeueAfter > requeueAfter {
		controller.requeueAfter = requeueAfter
	}
}

func (controller *Controller) reconcileDynaKube(ctx context.Context, dk *dynakube.DynaKube) error {
	log := logd.FromContext(ctx)

	err := controller.istioReconciler.ReconcileAPIURL(ctx, dk)
	if err != nil {
		return errors.WithMessage(err, "failed to reconcile istio objects for API url")
	}

	dtClient, err := controller.setupTokensAndClient(ctx, dk)
	if err != nil {
		return err
	}

	dk.Status.KubeSystemUUID = controller.clusterID

	log.Info("start reconciling deployment meta data")

	err = controller.deploymentMetadataReconciler.Reconcile(ctx, dk)
	if err != nil {
		return err
	}

	if err := controller.proxyReconciler.Reconcile(ctx, dk); err != nil {
		log.Info("could not reconcile proxy resources")

		return err
	}

	log.Info("start reconciling operator root CA")

	if err := tls.VerifyCA(ctx, controller.client, dk); err != nil {
		log.Info("could not reconcile operator root CA")

		return err
	}

	return controller.reconcileComponents(ctx, dtClient, dk)
}

func (controller *Controller) setupTokensAndClient(ctx context.Context, dk *dynakube.DynaKube) (*dynatrace.Client, error) {
	log := logd.FromContext(ctx)

	tokenReader := token.NewReader(controller.apiReader, dk)

	tokens, err := tokenReader.ReadAndVerifyTokens(ctx)
	if err != nil {
		controller.setConditionTokenError(dk, err)

		return nil, err
	}

	apiTokenID := dttoken.PublicID(tokens.APIToken().Value)
	if apiTokenID != dk.Status.APIToken.PublicID {
		log.Audit("apiToken changed", "previous", dk.Status.APIToken.PublicID, "current", apiTokenID)
	}

	dataIngestTokenID := dttoken.PublicID(tokens.DataIngestToken().Value)
	if dataIngestTokenID != dk.Status.DataIngestToken.PublicID {
		log.Audit("dataIngestToken changed", "previous", dk.Status.DataIngestToken.PublicID, "current", dataIngestTokenID)
	}

	dk.Status.APIToken.PublicID = apiTokenID
	dk.Status.DataIngestToken.PublicID = dataIngestTokenID
	dk.Status.DataIngestToken.Platform = new(dttoken.IsPlatform(tokens.DataIngestToken().Value))

	controller.tokens = tokens

	dtClient, err := controller.dtClientFactory(ctx, controller.apiReader, dk, tokens.APIToken().String(), "", k8senv.GetOperatorDTClientConnectionTimeout(ctx))
	if err != nil {
		controller.setConditionTokenError(dk, err)

		return nil, err
	}

	err = controller.verifyTokens(ctx, dtClient.Token, dk)
	if err != nil {
		controller.setConditionTokenError(dk, err)

		return nil, err
	}

	controller.setConditionTokenReady(dk, token.CheckForDataIngestToken(tokens))

	return dtClient, nil
}

func (controller *Controller) reconcileComponents(ctx context.Context, dtClient *dynatrace.Client, dk *dynakube.DynaKube) error { //nolint:revive
	log := logd.FromContext(ctx)

	var componentErrors []error

	if err := controller.k8sEntityReconciler.Reconcile(ctx, dtClient.Settings, dk); err != nil {
		componentErrors = append(componentErrors, err)
	}

	// Other components push their self-monitoring data to this collector, so it goes before them.
	// It runs after the k8sEntityReconciler, as it needs .status.kubernetesClusterName.
	log.Info("start reconciling self-monitoring")

	if err := controller.selfMonitoringReconciler.Reconcile(ctx, dtClient.Images, dk); err != nil {
		log.Info("could not reconcile self-monitoring")

		componentErrors = append(componentErrors, err)
	}

	// Network zone needs to run before OA/AG
	if err := controller.networkZoneReconciler.Reconcile(ctx, dtClient.Settings, dk); err != nil {
		componentErrors = append(componentErrors, err)
	}

	log.Info("start reconciling ActiveGate")

	err := controller.reconcileActiveGate(ctx, dk, dtClient)
	if err != nil {
		log.Info("could not reconcile ActiveGate")

		componentErrors = append(componentErrors, err)
	}

	log.Debug("start reconciling KubernetesMonitoring")

	if err := controller.kubemonReconciler.Reconcile(ctx, dk, dtClient, controller.tokens); err != nil {
		if kubemon.IsTransientError(err) {
			// transient kubemon state (e.g. rollout in progress, connection info not ready) is not a component error
			controller.setRequeueAfterIfNewIsShorter(fastRequeueInterval)
		} else {
			log.Info("could not reconcile KubernetesMonitoring")

			componentErrors = append(componentErrors, err)
		}
	}

	if err := controller.extensionReconciler.Reconcile(ctx, dtClient.Images, dk); err != nil {
		log.Info("could not reconcile Extensions")

		componentErrors = append(componentErrors, err)
	}

	log.Info("start reconciling otel-collector")

	if err := controller.oTelColReconciler.Reconcile(ctx, dtClient.Images, dk); err != nil {
		log.Info("could not reconcile otelc")

		componentErrors = append(componentErrors, err)
	}

	log.Info("start reconciling KSPM")

	if err := controller.kspmReconciler.Reconcile(ctx, dtClient, dk); err != nil {
		log.Info("could not reconcile kspm")

		componentErrors = append(componentErrors, err)
	}

	log.Info("start reconciling LogMonitoring")

	err = controller.logMonitoringReconciler.Reconcile(ctx, dtClient, dk)
	if err != nil {
		if oaconnectioninfo.IsPostponedError(err) || errors.Is(err, logmondaemonset.KubernetesSettingsNotAvailableError) {
			controller.setRequeueAfterIfNewIsShorter(fastRequeueInterval)

			return goerrors.Join(componentErrors...)
		}

		log.Info("could not reconcile LogMonitoring")

		componentErrors = append(componentErrors, err)
	}

	log.Info("start reconciling app injection")

	err = controller.injectionReconciler.Reconcile(ctx, dtClient, dk)
	if err != nil {
		if oaconnectioninfo.IsPostponedError(err) {
			// missing or stale communication endpoints is not an error per se, just make sure next the reconciliation is happening ASAP
			// this situation will clear itself after AG has been started or re-registered
			controller.setRequeueAfterIfNewIsShorter(fastRequeueInterval)

			return goerrors.Join(componentErrors...)
		}

		log.Info("could not reconcile app injection")

		componentErrors = append(componentErrors, err)
	}

	log.Info("start reconciling OneAgent")

	err = controller.oneAgentReconciler.Reconcile(ctx, dk, dtClient, controller.tokens)
	if err != nil {
		if oaconnectioninfo.IsPostponedError(err) {
			// missing or stale communication endpoints is not an error per se, just make sure next the reconciliation is happening ASAP
			// this situation will clear itself after AG has been started or re-registered
			controller.setRequeueAfterIfNewIsShorter(fastRequeueInterval)

			return goerrors.Join(componentErrors...)
		}

		log.Info("could not reconcile OneAgent")

		componentErrors = append(componentErrors, err)
	}

	return goerrors.Join(componentErrors...)
}

func (controller *Controller) createDynakubeMapper(ctx context.Context, dk *dynakube.DynaKube) *mapper.DynakubeMapper {
	dkMapper := mapper.NewDynakubeMapper(ctx, controller.client, controller.apiReader, controller.operatorNamespace, dk)

	return &dkMapper
}

// Verify the provided tokens for structural and functional correctness. The former checks that there aren't any unexpected characters in the token values and
// the latter validates the token scopes using the tenant API.
// If a platform token is provided, no API call is made and all optional scope related fields and conditions are cleared from the status.
func (controller *Controller) verifyTokens(ctx context.Context, dtClient tokenclient.Client, dk *dynakube.DynaKube) error {
	err := controller.tokens.VerifyValues()
	if err != nil {
		return err
	}

	if controller.tokens.HasPlatformToken() {
		dk.Status.APIToken.Platform = new(true)

		logd.FromContext(ctx).Debug("skipping token scope lookup due to platform token")

		// Scope related conditions are obsolete when using a platform token
		_ = meta.RemoveStatusCondition(&dk.Status.Conditions, conditionTypeAPITokenSettingsRead)
		_ = meta.RemoveStatusCondition(&dk.Status.Conditions, conditionTypeAPITokenSettingsWrite)
		_ = meta.RemoveStatusCondition(&dk.Status.Conditions, conditionTypeAPITokenOptionalScopes)
		// Also clear the optional scopes from the status
		dk.Status.APIToken.AvailableOptionalScopes.SettingsRead = nil
		dk.Status.APIToken.AvailableOptionalScopes.SettingsWrite = nil

		return nil
	}

	dk.Status.APIToken.Platform = new(false)

	err = controller.verifyTokenScopes(ctx, dtClient, dk)
	if err != nil {
		return err
	}

	return nil
}

func (controller *Controller) verifyTokenScopes(ctx context.Context, dtClient tokenclient.Client, dk *dynakube.DynaKube) error {
	log := logd.FromContext(ctx)
	tokens := controller.tokens.AddFeatureScopesToTokens()

	optionalScopes, err := tokens.VerifyScopes(ctx, dtClient, dk)
	if err != nil {
		return err
	}

	log.Info("token verified")
	controller.updateOptionalScopesConditions(dk, optionalScopes)

	return nil
}

func (controller *Controller) updateOptionalScopesConditions(dk *dynakube.DynaKube, optionalScopes map[string]token.OptionalScope) {
	unavailableScopes := []string{}

	for _, scope := range tokenclient.OptionalScopes {
		optionalScope := optionalScopes[scope]
		switch {
		case optionalScope.Available:
			optionalscope.SetAvailable(dk, scope)
		case optionalScope.IsMissing():
			optionalscope.SetMissing(dk, scope)
			unavailableScopes = append(unavailableScopes, scope)
		default:
			optionalscope.SetMissing(dk, scope)
		}
	}

	if len(unavailableScopes) > 0 {
		k8sconditions.SetOptionalScopeMissing(&dk.Status.Conditions, conditionTypeAPITokenOptionalScopes, strings.Join(unavailableScopes, ",")+" optional scope(s) not available, some features may not work")
	} else {
		_ = meta.RemoveStatusCondition(&dk.Status.Conditions, conditionTypeAPITokenOptionalScopes)
	}

	_ = meta.RemoveStatusCondition(&dk.Status.Conditions, conditionTypeAPITokenSettingsRead)
	_ = meta.RemoveStatusCondition(&dk.Status.Conditions, conditionTypeAPITokenSettingsWrite)
}

func lastErrorFromCondition(dkStatus *dynakube.DynaKubeStatus) error {
	oldCondition := meta.FindStatusCondition(dkStatus.Conditions, dynakube.TokenConditionType)
	if oldCondition != nil && oldCondition.Reason != dynakube.ReasonTokenReady {
		return errors.New(oldCondition.Message)
	}

	return nil
}
