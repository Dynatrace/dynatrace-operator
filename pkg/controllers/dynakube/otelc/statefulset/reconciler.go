// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package statefulset

import (
	"context"

	"github.com/Dynatrace/dynatrace-operator/pkg/api"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	dtimage "github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/image"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/otelc/configuration"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/token"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/registry"
	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/hasher"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8saffinity"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sconditions"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8slabel"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8ssecuritycontext"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8stopology"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8sconfigmap"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8ssecret"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8sstatefulset"
	"github.com/pkg/errors"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	serviceAccountName                                  = "dynatrace" + consts.OTelCollectorNameSuffix
	annotationTelemetryIngestSecretHash                 = api.InternalFlagPrefix + "telemetry-ingest-secret-hash"
	annotationTelemetryIngestConfigurationConfigMapHash = api.InternalFlagPrefix + "telemetry-ingest-config-hash"
	annotationDataIngestTokenSecretHash                 = api.InternalFlagPrefix + "data-ingest-token-hash"
	annotationProxyHash                                 = api.InternalFlagPrefix + "proxy-hash"
	annotationActiveGateTLSSecretHash                   = api.InternalFlagPrefix + "activegate-tls-secret-hash"
	annotationTrustedCAsHash                            = api.InternalFlagPrefix + "trustedcas-hash"

	runAs int64 = 10001

	conditionType string = "OtelStatefulSet"
)

type Reconciler struct {
	client    client.Client
	apiReader client.Reader
}

func NewReconciler(clt client.Client, apiReader client.Reader) *Reconciler {
	return &Reconciler{
		client:    clt,
		apiReader: apiReader,
	}
}

type imageResolver struct{ *dynakube.DynaKube }

func (r imageResolver) GetImage() string {
	return r.Spec.Templates.OpenTelemetryCollector.ImageRef.String()
}
func (r imageResolver) SetImage(imageURI string) { r.Status.OTelCollector.ResolvedImage = imageURI }

func (r *Reconciler) Reconcile(ctx context.Context, imageClient dtimage.Client, dk *dynakube.DynaKube) error {
	ctx, log := logd.NewFromContext(ctx, "statefulset")
	if dk.TelemetryIngest().IsEnabled() {
		if err := registry.ResolveImage(ctx, imageResolver{dk}, imageClient, dtimage.OTelCollector); err != nil {
			return err
		}

		return r.createOrUpdateStatefulset(ctx, dk)
	} else { // do cleanup or
		if meta.FindStatusCondition(*dk.Conditions(), conditionType) == nil {
			return nil
		}
		defer meta.RemoveStatusCondition(dk.Conditions(), conditionType)

		sts, err := k8sstatefulset.Build(dk, dk.OTelCollectorStatefulsetName(), corev1.Container{})
		if err != nil {
			log.Error(err, "could not build "+dk.OTelCollectorStatefulsetName()+" during cleanup")

			return err
		}

		err = k8sstatefulset.Query(r.client, r.apiReader).Delete(ctx, sts)
		if err != nil {
			log.Error(err, "failed to clean up "+dk.OTelCollectorStatefulsetName()+" statufulset")

			return nil
		}

		return nil
	}
}

func (r *Reconciler) createOrUpdateStatefulset(ctx context.Context, dk *dynakube.DynaKube) error {
	log := logd.FromContext(ctx)
	if !r.checkDataIngestTokenExists(ctx, dk) {
		msg := "data ingest token is missing, but it's required for telemetery ingest"
		k8sconditions.SetDataIngestTokenMissing(dk.Conditions(), dynakube.TokenConditionType, msg)

		log.Error(errors.New(msg), "could not create or update statefulset")

		return nil
	}

	appLabels := buildAppLabels(dk.Name)

	templateAnnotations, err := r.buildTemplateAnnotations(ctx, dk)
	if err != nil {
		return err
	}

	topologySpreadConstraints := k8stopology.MaxOnePerNode(appLabels)
	if len(dk.Spec.Templates.OpenTelemetryCollector.TopologySpreadConstraints) > 0 {
		topologySpreadConstraints = dk.Spec.Templates.OpenTelemetryCollector.TopologySpreadConstraints
	}

	replicas, err := k8sstatefulset.ResolveReplicas(ctx, r.apiReader, client.ObjectKey{Name: dk.OTelCollectorStatefulsetName(), Namespace: dk.Namespace}, dk.Spec.Templates.OpenTelemetryCollector.Replicas)
	if err != nil {
		return err
	}

	sts, err := k8sstatefulset.Build(
		dk, dk.OTelCollectorStatefulsetName(), getContainer(dk, replicas),
		k8sstatefulset.SetReplicas(replicas),
		k8sstatefulset.SetPodManagementPolicy(appsv1.ParallelPodManagement),
		k8sstatefulset.SetAllLabels(appLabels.BuildLabels(), appLabels.BuildMatchLabels(), appLabels.BuildLabels(), dk.Spec.Templates.OpenTelemetryCollector.Labels),
		k8sstatefulset.SetAllAnnotations(nil, templateAnnotations),
		k8sstatefulset.SetAffinity(buildAffinity()),
		k8sstatefulset.SetServiceAccount(serviceAccountName),
		k8sstatefulset.SetNodeSelector(dk.Spec.Templates.OpenTelemetryCollector.NodeSelector),
		k8sstatefulset.SetTolerations(dk.Spec.Templates.OpenTelemetryCollector.Tolerations),
		k8sstatefulset.SetTopologySpreadConstraints(topologySpreadConstraints),
		k8sstatefulset.SetSecurityContext(buildPodSecurityContext()),
		k8sstatefulset.SetRollingUpdateStrategyType(),
		k8sstatefulset.SetImagePullSecrets(dk.CustomPullSecretReferences()),
		setVolumes(dk),
	)
	if err != nil {
		k8sconditions.SetKubeAPIError(dk.Conditions(), conditionType, err)

		return err
	}

	_, err = k8sstatefulset.Query(r.client, r.apiReader).WithOwner(dk).CreateOrUpdate(ctx, sts)
	if err != nil {
		log.Info("failed to create/update " + dk.OTelCollectorStatefulsetName() + " statefulset")
		k8sconditions.SetKubeAPIError(dk.Conditions(), conditionType, err)

		return err
	}

	k8sconditions.SetStatefulSetCreated(dk.Conditions(), conditionType, sts.Name)

	return nil
}

func (r *Reconciler) buildTemplateAnnotations(ctx context.Context, dk *dynakube.DynaKube) (map[string]string, error) {
	templateAnnotations := map[string]string{}

	if dk.Spec.Templates.OpenTelemetryCollector.Annotations != nil {
		templateAnnotations = k8ssecuritycontext.RemoveAppArmorAnnotation(dk.Spec.Templates.OpenTelemetryCollector.Annotations, containerName)
	}

	if dk.TelemetryIngest().TLSRefName != "" {
		tlsSecretHash, err := r.calculateSecretHash(ctx, dk.TelemetryIngest().TLSRefName, dk.Namespace)
		if err != nil {
			return nil, err
		}

		templateAnnotations[annotationTelemetryIngestSecretHash] = tlsSecretHash
	}

	configConfigMapHash, err := r.calculateConfigMapHash(ctx, configuration.GetConfigMapName(dk.Name), dk.Namespace)
	if err != nil {
		return nil, err
	}

	templateAnnotations[annotationTelemetryIngestConfigurationConfigMapHash] = configConfigMapHash

	dataIngestTokenHash, err := r.calculateDataIngestTokenHash(ctx, dk)
	if err != nil {
		return nil, err
	}

	templateAnnotations[annotationDataIngestTokenSecretHash] = dataIngestTokenHash

	if dk.HasProxy() {
		templateAnnotations[annotationProxyHash] = dk.Status.ProxyURLHash
	}

	// TODO remove once the otelc supports native hot reload
	agTLSSecretHash, err := r.calculateActiveGateTLSSecretHash(ctx, dk)
	if err != nil {
		return nil, err
	}

	if agTLSSecretHash != "" {
		templateAnnotations[annotationActiveGateTLSSecretHash] = agTLSSecretHash
	}

	trustedCAsHash, err := r.calculateTrustedCAsHash(ctx, dk)
	if err != nil {
		return nil, err
	}

	if trustedCAsHash != "" {
		templateAnnotations[annotationTrustedCAsHash] = trustedCAsHash
	}

	return templateAnnotations, nil
}

func (r *Reconciler) calculateActiveGateTLSSecretHash(ctx context.Context, dk *dynakube.DynaKube) (string, error) {
	if !dk.IsAGCertificateNeeded() {
		return "", nil
	}

	tlsSecret, err := k8ssecret.Query(r.client, r.client).Get(ctx, types.NamespacedName{
		Name:      dk.ActiveGate().GetTLSSecretName(),
		Namespace: dk.Namespace,
	})
	if k8serrors.IsNotFound(err) {
		return "", nil
	}

	if err != nil {
		return "", errors.WithStack(err)
	}

	// only server.crt is mounted from the ActiveGate TLS secret
	certData := tlsSecret.Data[consts.TLSServerCrtDataName]
	if len(certData) == 0 {
		return "", nil
	}

	hash, err := hasher.GenerateSecureHash(certData)
	if err != nil {
		return "", errors.Wrap(err, "failed to hash ActiveGate TLS secret")
	}

	return hash, nil
}

func (r *Reconciler) calculateTrustedCAsHash(ctx context.Context, dk *dynakube.DynaKube) (string, error) {
	if !dk.IsCACertificateNeeded() {
		return "", nil
	}

	trustedCAs, err := dk.TrustedCAs(ctx, r.client)
	if k8serrors.IsNotFound(err) {
		return "", nil
	}

	if err != nil {
		return "", errors.WithStack(err)
	}

	if len(trustedCAs) == 0 {
		return "", nil
	}

	hash, err := hasher.GenerateSecureHash(trustedCAs)
	if err != nil {
		return "", errors.Wrap(err, "failed to hash trusted CAs")
	}

	return hash, nil
}

func (r *Reconciler) calculateSecretHash(ctx context.Context, secretName string, namespace string) (string, error) {
	secrets := k8ssecret.Query(r.client, r.client)

	tlsSecret, err := secrets.Get(ctx, types.NamespacedName{
		Name:      secretName,
		Namespace: namespace,
	})
	if err != nil {
		return "", err
	}

	tlsSecretHash, err := hasher.GenerateSecureHash(tlsSecret.Data)
	if err != nil {
		return "", err
	}

	return tlsSecretHash, nil
}

func (r *Reconciler) calculateConfigMapHash(ctx context.Context, configMapName string, namespace string) (string, error) {
	query := k8sconfigmap.Query(r.client, r.client)

	configConfigMap, err := query.Get(ctx, types.NamespacedName{
		Name:      configMapName,
		Namespace: namespace,
	})
	if err != nil {
		return "", err
	}

	configConfigMaptHash, err := hasher.GenerateSecureHash(configConfigMap.Data)
	if err != nil {
		return "", err
	}

	return configConfigMaptHash, nil
}

func (r *Reconciler) calculateDataIngestTokenHash(ctx context.Context, dk *dynakube.DynaKube) (string, error) {
	tokenReader := token.NewReader(r.apiReader, dk)

	tokens, err := tokenReader.ReadTokens(ctx)
	if err != nil {
		return "", err
	}

	return hasher.GenerateSecureHash(tokens.DataIngestToken().Value)
}

func (r *Reconciler) checkDataIngestTokenExists(ctx context.Context, dk *dynakube.DynaKube) bool {
	tokenReader := token.NewReader(r.apiReader, dk)

	tokens, err := tokenReader.ReadAndVerifyTokens(ctx)
	if err != nil {
		return false
	}

	return token.CheckForDataIngestToken(tokens)
}

func getReplicas(dk *dynakube.DynaKube) int32 {
	if dk.Spec.Templates.OpenTelemetryCollector.Replicas != nil {
		return *dk.Spec.Templates.OpenTelemetryCollector.Replicas
	}

	return defaultReplicas
}

func buildSecurityContext(dk *dynakube.DynaKube) *corev1.SecurityContext {
	return &corev1.SecurityContext{
		Privileged:               new(false),
		AllowPrivilegeEscalation: new(false),
		ReadOnlyRootFilesystem:   new(true),
		RunAsNonRoot:             new(true),
		RunAsUser:                new(runAs),
		RunAsGroup:               new(runAs),
		Capabilities: &corev1.Capabilities{
			Drop: []corev1.Capability{
				"ALL",
			},
		},
		SeccompProfile: &corev1.SeccompProfile{
			Type: corev1.SeccompProfileTypeRuntimeDefault,
		},
		AppArmorProfile: k8ssecuritycontext.GetAppArmorProfile(dk.Spec.Templates.OpenTelemetryCollector.Annotations, containerName),
	}
}

func buildPodSecurityContext() *corev1.PodSecurityContext {
	return &corev1.PodSecurityContext{
		FSGroup: new(runAs),
		SeccompProfile: &corev1.SeccompProfile{
			Type: corev1.SeccompProfileTypeRuntimeDefault,
		},
	}
}

func buildAppLabels(dkName string) *k8slabel.AppLabels {
	return k8slabel.NewAppLabels(k8slabel.OTelColComponentLabel, dkName, k8slabel.OTelColComponentLabel, "")
}

func buildAffinity() corev1.Affinity {
	return k8saffinity.NewMultiArchNodeAffinity()
}
