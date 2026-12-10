// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package oneagent

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"time"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/scheme"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace"
	dtimage "github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/image"
	oaclient "github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/oneagent"
	dtversion "github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/version"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/connectioninfo"
	oaconnectioninfo "github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/connectioninfo/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/deploymentmetadata"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/dtpullsecret"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/oneagent/daemonset"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/token"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/version"
	"github.com/Dynatrace/dynatrace-operator/pkg/injection/namespace/bootstrapperconfig"
	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/hasher"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sconditions"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8slabel"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8smeta"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8sconfigmap"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8sdaemonset"
	"github.com/pkg/errors"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

const (
	defaultUpdateInterval = 5 * time.Minute
	updateEnvVar          = "ONEAGENT_OPERATOR_UPDATE_INTERVAL"
	oldDsName             = "classic"
)

type connectionInfoReconciler interface {
	Reconcile(ctx context.Context, oaClient oaclient.Client, dk *dynakube.DynaKube) error
}

type versionReconciler interface {
	ReconcileOneAgent(ctx context.Context, dk *dynakube.DynaKube, imageClient dtimage.Client, versionClient dtversion.Client) error
}

// NewReconciler initializes a new Reconciler instance
func NewReconciler(
	client client.Client,
	apiReader client.Reader,
	clusterID string,
) *Reconciler {
	return &Reconciler{
		client:                   client,
		apiReader:                apiReader,
		clusterID:                clusterID,
		configmap:                k8sconfigmap.Query(client, apiReader),
		daemonset:                k8sdaemonset.Query(client, apiReader),
		connectionInfoReconciler: oaconnectioninfo.NewReconciler(client, apiReader),
		versionReconciler:        version.NewReconciler(apiReader),
	}
}

type Reconciler struct {
	// This client, initialized using mgr.Client() above, is a split client
	// that reads objects from the cache and writes to the apiserver
	client                   client.Client
	apiReader                client.Reader
	connectionInfoReconciler connectionInfoReconciler
	versionReconciler        versionReconciler
	configmap                k8sconfigmap.QueryObject
	daemonset                k8sdaemonset.QueryObject
	clusterID                string
}

// Reconcile reads that state of the cluster for a OneAgent object and makes changes based on the state read
// and what is in the OneAgent.Spec
//
// Note:
// The Controller will requeue the Request to be processed again if the returned error is non-nil or
// Result.Requeue is true, otherwise upon completion it will remove the work from the queue.
func (r *Reconciler) Reconcile(ctx context.Context, dk *dynakube.DynaKube, dtClient *dynatrace.Client, tokens token.Tokens) error {
	ctx, log := logd.NewFromContext(ctx, "oneagent")
	log.Info("reconciling OneAgent")

	err := r.versionReconciler.ReconcileOneAgent(ctx, dk, dtClient.Images, dtClient.Version)
	if err != nil {
		return err
	}

	err = r.connectionInfoReconciler.Reconcile(ctx, dtClient.OneAgent, dk)
	if errors.Is(err, oaclient.NoCommunicationEndpointsError) { // This only informational
		log.Info("OneAgents are not yet able to communicate with tenant, no direct route or ready ActiveGate available, postponing OneAgent deployment")

		if dk.Spec.NetworkZone != "" {
			log.Info("A network zone has been configured for DynaKube, check that there a working ActiveGate ready for that network zone", "network zone", dk.Spec.NetworkZone)
		}
	}

	if errors.Is(err, oaclient.StaleNetworkZoneEndpointsError) { // This only informational
		log.Info("OneAgent endpoints do not yet advertise every local ActiveGate Service IP, postponing OneAgent deployment until the ActiveGate has re-registered")
	}

	if err != nil {
		return err
	}

	if !dk.OneAgent().IsDaemonsetRequired() {
		return r.cleanUp(ctx, dk)
	}

	err = dtpullsecret.NewReconciler(r.client, r.apiReader).Reconcile(ctx, dk, tokens)
	if err != nil {
		return err
	}

	log.Info("At least one communication host is provided, deploying OneAgent")

	err = r.createOneAgentTenantConnectionInfoConfigMap(ctx, dk)
	if err != nil {
		return err
	}

	err = r.reconcileRollout(ctx, dk)
	if err != nil {
		return err
	}

	err = r.updateInstancesStatus(ctx, dk)
	if err != nil {
		return err
	}

	log.Info("reconciled " + deploymentmetadata.GetOneAgentDeploymentType(dk))

	return nil
}

func (r *Reconciler) cleanUp(ctx context.Context, dk *dynakube.DynaKube) error {
	log := logd.FromContext(ctx)
	log.Info("removing OneAgent daemonSet")

	if meta.FindStatusCondition(*dk.Conditions(), oaConditionType) == nil {
		return nil // no condition == nothing is there to clean up
	}

	err := r.deleteOneAgentTenantConnectionInfoConfigMap(ctx, dk)
	if err != nil {
		log.Error(err, "failed to cleanup oneagent connection-info configmap") // error shouldn't block another cleanup
	}

	meta.RemoveStatusCondition(dk.Conditions(), oaConditionType)

	// be careful with OneAgent Status cleanup, as some things (ConnectionInfo) are shared with injection.
	// only cleanup things that are directly set in THIS reconciler
	dk.Status.OneAgent.Instances = nil
	dk.Status.OneAgent.LastInstanceStatusUpdate = nil

	return r.removeOneAgentDaemonSet(ctx, dk)
}

func (r *Reconciler) updateInstancesStatus(ctx context.Context, dk *dynakube.DynaKube) error {
	log := logd.FromContext(ctx)
	updInterval := defaultUpdateInterval

	if val := os.Getenv(updateEnvVar); val != "" {
		x, err := strconv.Atoi(val)
		if err != nil {
			log.Info("conversion of ONEAGENT_OPERATOR_UPDATE_INTERVAL failed")
		} else {
			updInterval = time.Duration(x) * time.Minute
		}
	}

	if k8smeta.TimeoutReached(dk.Status.OneAgent.LastInstanceStatusUpdate, updInterval) {
		now := metav1.Now()

		err := r.reconcileInstanceStatuses(ctx, dk)
		if err != nil {
			return err
		}

		dk.Status.OneAgent.LastInstanceStatusUpdate = &now

		log.Info("oneagent instance statuses reconciled")
	}

	return nil
}

func (r *Reconciler) createOneAgentTenantConnectionInfoConfigMap(ctx context.Context, dk *dynakube.DynaKube) error {
	log := logd.FromContext(ctx)
	configMapData := extractPublicData(dk)

	coreLabels := k8slabel.NewCoreLabels(dk.Name, k8slabel.OneAgentComponentLabel)

	configMap, err := k8sconfigmap.Build(dk,
		dk.OneAgent().GetConnectionInfoConfigMapName(),
		configMapData,
		k8sconfigmap.SetLabels(coreLabels.BuildLabels()),
	)
	if err != nil {
		return errors.WithStack(err)
	}

	_, err = r.configmap.CreateOrUpdate(ctx, configMap)
	if err != nil {
		log.Info("could not create or update configMap for connection info", "configMapName", configMap.Name)
		k8sconditions.SetKubeAPIError(dk.Conditions(), oaConditionType, err)

		return err
	}

	return nil
}

func (r *Reconciler) deleteOneAgentTenantConnectionInfoConfigMap(ctx context.Context, dk *dynakube.DynaKube) error {
	cm, _ := k8sconfigmap.Build(dk,
		dk.OneAgent().GetConnectionInfoConfigMapName(),
		nil,
	)

	return r.configmap.Delete(ctx, cm)
}

func extractPublicData(dk *dynakube.DynaKube) map[string]string {
	data := map[string]string{}

	if dk.Status.OneAgent.ConnectionInfo.TenantUUID != "" {
		data[connectioninfo.TenantUUIDKey] = dk.Status.OneAgent.ConnectionInfo.TenantUUID
	}

	if dk.Status.OneAgent.ConnectionInfo.Endpoints != "" {
		data[connectioninfo.CommunicationEndpointsKey] = dk.Status.OneAgent.ConnectionInfo.Endpoints
	}

	return data
}

func (r *Reconciler) reconcileRollout(ctx context.Context, dk *dynakube.DynaKube) error {
	log := logd.FromContext(ctx)
	// Define a new DaemonSet object
	dsDesired, err := r.buildDesiredDaemonSet(ctx, dk)
	if err != nil {
		log.Info("failed to get desired daemonset")
		setDaemonSetGenerationFailedCondition(dk.Conditions())

		return err
	}

	// Set OneAgent instance as the owner and controller
	if err := controllerutil.SetControllerReference(dk, dsDesired, scheme.Scheme); err != nil {
		return err
	}

	updated, err := r.daemonset.WithOwner(dk).CreateOrUpdate(ctx, dsDesired)
	if err != nil {
		log.Info("failed to roll out new OneAgent DaemonSet")
		k8sconditions.SetKubeAPIError(dk.Conditions(), oaConditionType, err)

		return err
	}

	if updated {
		log.Info("rolled out new OneAgent DaemonSet")
	}

	// The condition is set regardless of `updated`, otherwise a previous error condition would never be cleared
	// when the DaemonSet is already in its desired state.
	setDaemonSetCreatedCondition(dk.Conditions())

	// remove old daemonset with feature in name, done on every reconcile so a failed removal is retried
	oldClassicDaemonset := &appsv1.DaemonSet{
		Name:      fmt.Sprintf("%s-%s", dk.Name, oldDsName),
		Namespace: dk.Namespace,
	}

	err = r.client.Delete(ctx, oldClassicDaemonset)
	if err == nil {
		log.Info("removed oneagent daemonset with feature in name")
	} else if !k8serrors.IsNotFound(err) {
		log.Info("failed to remove oneagent daemonset with feature in name")
		k8sconditions.SetKubeAPIError(dk.Conditions(), oaConditionType, err)

		return err
	}

	return nil
}

func (r *Reconciler) getOneagentPods(ctx context.Context, dk *dynakube.DynaKube, feature string) ([]corev1.Pod, []client.ListOption, error) {
	agentVersion := dk.OneAgent().GetVersion()
	appLabels := k8slabel.NewAppLabels(k8slabel.OneAgentComponentLabel, dk.Name,
		feature, agentVersion)
	podList := &corev1.PodList{}
	listOps := []client.ListOption{
		client.InNamespace(dk.GetNamespace()),
		client.MatchingLabels(appLabels.BuildLabels()),
	}
	err := r.client.List(ctx, podList, listOps...)

	return podList.Items, listOps, err
}

func (r *Reconciler) buildDesiredDaemonSet(ctx context.Context, dk *dynakube.DynaKube) (*appsv1.DaemonSet, error) {
	var ds *appsv1.DaemonSet

	processGroupConfigHash, err := r.getProcessGroupConfigHash(ctx, dk)
	if err != nil {
		return nil, err
	}

	switch {
	case dk.OneAgent().IsClassicFullStackMode():
		ds, err = daemonset.NewClassicFullStack(dk, r.clusterID).BuildDaemonSet(ctx)
	case dk.OneAgent().IsHostMonitoringMode():
		ds, err = daemonset.NewHostMonitoring(dk, r.clusterID, processGroupConfigHash).BuildDaemonSet(ctx)
	case dk.OneAgent().IsCloudNativeFullstackMode():
		ds, err = daemonset.NewCloudNativeFullStack(dk, r.clusterID, processGroupConfigHash).BuildDaemonSet(ctx)
	}

	if err != nil {
		return nil, err
	}

	agTLSCertHash, err := r.getActiveGateTLSCertHash(ctx, dk)
	if err != nil {
		return nil, err
	}

	trustedCAsHash, err := r.getTrustedCAsHash(ctx, dk)
	if err != nil {
		return nil, err
	}

	if agTLSCertHash != "" {
		ds.Spec.Template.Annotations[daemonset.AnnotationActiveGateTLSCertHash] = agTLSCertHash
	}

	if trustedCAsHash != "" {
		ds.Spec.Template.Annotations[daemonset.AnnotationTrustedCAHash] = trustedCAsHash
	}

	if dk.NeedsOneAgentProxy() {
		ds.Spec.Template.Annotations[daemonset.AnnotationProxyHash] = dk.Status.ProxyURLHash
	}

	dsHash, err := hasher.GenerateSecureHash(ds)
	if err != nil {
		return nil, err
	}

	ds.Annotations[hasher.AnnotationHash] = dsHash

	return ds, nil
}

func (r *Reconciler) reconcileInstanceStatuses(ctx context.Context, dk *dynakube.DynaKube) error {
	pods, listOpts, err := r.getOneagentPods(ctx, dk, deploymentmetadata.GetOneAgentDeploymentType(dk))
	if err != nil {
		handlePodListError(ctx, err, listOpts)
	}

	instanceStatuses := getInstanceStatuses(pods)
	if err != nil {
		if len(instanceStatuses) == 0 {
			return err
		}
	}

	if dk.Status.OneAgent.Instances == nil || !reflect.DeepEqual(dk.Status.OneAgent.Instances, instanceStatuses) {
		dk.Status.OneAgent.Instances = instanceStatuses

		return err
	}

	return err
}

func (r *Reconciler) removeOneAgentDaemonSet(ctx context.Context, dk *dynakube.DynaKube) error {
	oneAgentDaemonSet := appsv1.DaemonSet{Name: dk.OneAgent().GetDaemonsetName(), Namespace: dk.Namespace}

	return client.IgnoreNotFound(r.client.Delete(ctx, &oneAgentDaemonSet))
}

func (r *Reconciler) getProcessGroupConfigHash(ctx context.Context, dk *dynakube.DynaKube) (string, error) {
	var secret corev1.Secret

	err := r.apiReader.Get(ctx, client.ObjectKey{Name: bootstrapperconfig.GetSourceConfigSecretName(dk.Name), Namespace: dk.Namespace}, &secret)
	if k8serrors.IsNotFound(err) {
		return "", nil
	}

	if err != nil {
		return "", errors.WithStack(err)
	}

	pgcData := secret.Data[bootstrapperconfig.DeclarativeInputFileName]
	if pgcData == nil {
		return "", nil
	}

	return hasher.GenerateHash(pgcData)
}

func (r *Reconciler) getActiveGateTLSCertHash(ctx context.Context, dk *dynakube.DynaKube) (string, error) {
	// the cert is only mounted into the OneAgent when it is transferred
	if !dk.ActiveGate().HasCaCertForOA() {
		return "", nil
	}

	tlsData, err := dk.ActiveGateTLSData(ctx, r.apiReader)
	if err != nil && !k8serrors.IsNotFound(err) {
		return "", err
	}

	// only server.crt is mounted from the ActiveGate TLS secret
	certData := tlsData[consts.TLSServerCrtDataName]
	if len(certData) == 0 {
		return "", nil
	}

	return hasher.GenerateSecureHash(certData)
}

func (r *Reconciler) getTrustedCAsHash(ctx context.Context, dk *dynakube.DynaKube) (string, error) {
	caData, err := dk.TrustedCAs(ctx, r.apiReader)
	if err != nil && !k8serrors.IsNotFound(err) {
		return "", err
	}

	if len(caData) == 0 {
		return "", nil
	}

	return hasher.GenerateSecureHash(caData)
}

func getInstanceStatuses(pods []corev1.Pod) map[string]oneagent.Instance {
	instanceStatuses := make(map[string]oneagent.Instance)

	for _, pod := range pods {
		instanceStatuses[pod.Spec.NodeName] = oneagent.Instance{
			PodName:   pod.Name,
			IPAddress: pod.Status.HostIP,
		}
	}

	return instanceStatuses
}
