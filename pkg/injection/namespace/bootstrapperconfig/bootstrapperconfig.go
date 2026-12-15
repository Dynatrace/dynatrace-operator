// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package bootstrapperconfig

import (
	"context"
	"encoding/json"
	goerrors "errors"
	"fmt"
	"maps"
	"strconv"

	"github.com/Dynatrace/dynatrace-bootstrapper/pkg/configure/enrichment/endpoint"
	"github.com/Dynatrace/dynatrace-bootstrapper/pkg/configure/oneagent/ca"
	"github.com/Dynatrace/dynatrace-bootstrapper/pkg/configure/oneagent/curl"
	"github.com/Dynatrace/dynatrace-bootstrapper/pkg/configure/oneagent/pmc"
	"github.com/Dynatrace/dynatrace-operator/cmd/bootstrapper/download"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/token"
	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8sconditions"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8slabel"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8ssecret"
	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	ConfigConditionType     = "BootstrapperConfig"
	CertsConditionType      = "BootstrapperCertsConfig"
	PullSecretConditionType = "BootstrapperPullSecret"
)

type secretInfo struct {
	// name is how the replicated Secret will be present in the user NS.
	// Does not need to depend on the name of the DynaKube, as only 1 DynaKube can monitor 1 NS
	name string

	// sourceName is the name of the Secret in the Operator's NS that will be replicated into user NSs.
	// Should depend on the name of the Dynakube, as there can be multiple DynaKubes in the Operator's NS.
	sourceName string

	// conditionType is the condition meant to be used for showing the state of the Secret replication.
	// As we can query many namespaces, this is to optimize how often we do that.
	conditionType string

	// secretType is needed as we replicate multiple types of secrets.
	secretType corev1.SecretType

	data map[string][]byte
}

// SecretGenerator manages the bootstrapper init secret generation for the user namespaces.
type SecretGenerator struct {
	client    client.Client
	dtClient  oneagent.Client
	apiReader client.Reader
	secrets   k8ssecret.QueryObject
}

func NewSecretGenerator(client client.Client, apiReader client.Reader, dtClient oneagent.Client) *SecretGenerator {
	return &SecretGenerator{
		client:    client,
		dtClient:  dtClient,
		apiReader: apiReader,
		secrets:   k8ssecret.Query(client, apiReader),
	}
}

// GenerateForDynakube creates/updates the init secret for EVERY namespace for the given dynakube.
// Used by the dynakube controller during reconcile.
func (s *SecretGenerator) GenerateForDynakube(ctx context.Context, dk *dynakube.DynaKube, namespaces []corev1.Namespace) error {
	ctx, log := logd.NewFromContext(ctx, "bootstrapper-config")
	log.Info("reconciling namespace bootstrapper init secret")

	configErr := s.reconcileConfig(ctx, dk, namespaces)
	certsErr := s.reconcileCerts(ctx, dk, namespaces)

	var pullSecretErr error
	if dk.FF().IsPullSecretReplicationEnabled() {
		pullSecretErr = s.reconcilePullSecret(ctx, dk, namespaces)
	} else if meta.FindStatusCondition(*dk.Conditions(), PullSecretConditionType) != nil {
		err := cleanupPullSecrets(ctx, s.client, s.apiReader, namespaces, dk)
		if err != nil {
			log.Error(err, "failed to cleanup bootstrapper pull secrets")
		}
	}

	return goerrors.Join(configErr, certsErr, pullSecretErr)
}

func (s *SecretGenerator) reconcileConfig(ctx context.Context, dk *dynakube.DynaKube, namespaces []corev1.Namespace) error {
	data, annotations, err := s.generateConfig(ctx, dk)
	if err != nil {
		return errors.WithStack(err)
	}

	if len(data) == 0 {
		return nil
	}

	si := secretInfo{
		name:          consts.BootstrapperInitSecretName,
		sourceName:    GetSourceConfigSecretName(dk.Name),
		conditionType: ConfigConditionType,
		secretType:    corev1.SecretTypeOpaque,
		data:          data,
	}

	err = s.createSourceForWebhook(ctx, dk, annotations, si)
	if err != nil {
		return err
	}

	return s.createSecretForNSlist(ctx, dk, namespaces, si)
}

func (s *SecretGenerator) reconcileCerts(ctx context.Context, dk *dynakube.DynaKube, namespaces []corev1.Namespace) error {
	certs, err := s.generateCerts(ctx, dk)
	if err != nil {
		return errors.WithStack(err)
	}

	if len(certs) != 0 {
		si := secretInfo{
			name:          consts.BootstrapperInitCertsSecretName,
			sourceName:    GetSourceCertsSecretName(dk.Name),
			conditionType: CertsConditionType,
			secretType:    corev1.SecretTypeOpaque,
			data:          certs,
		}

		err = s.createSourceForWebhook(ctx, dk, nil, si)
		if err != nil {
			return err
		}

		// Create the certs secret for all namespaces
		return s.createSecretForNSlist(ctx, dk, namespaces, si)
	}

	if meta.FindStatusCondition(*dk.Conditions(), CertsConditionType) != nil {
		return cleanupCerts(ctx, s.client, s.apiReader, namespaces, dk)
	}

	return nil
}

func (s *SecretGenerator) reconcilePullSecret(ctx context.Context, dk *dynakube.DynaKube, namespaces []corev1.Namespace) error {
	secret, err := s.generatePullSecret(ctx, dk)
	if err != nil {
		return errors.WithStack(err)
	}

	if len(secret) != 0 {
		si := secretInfo{
			name:          consts.BootstrapperPullSecretName,
			sourceName:    GetSourcePullSecretName(dk.Name),
			conditionType: PullSecretConditionType,
			secretType:    corev1.SecretTypeDockerConfigJson,
			data:          secret,
		}

		err = s.createSourceForWebhook(ctx, dk, nil, si)
		if err != nil {
			return err
		}

		// Create the pull secret for all namespaces
		// controllerutil.CreateOrUpdate can not be used because:
		//   cached client is needed to create a secret
		//   reader client is needed to read secrets from external namespaces
		//   controllerutil.CreateOrUpdate arguments allow to provide one kind of client (it is solvable)
		//   controllerutil.CreateOrUpdate performs GET secret per namespace what may have impact on the performance. See query.GetAllFromNamespaces
		return s.createSecretForNSlist(ctx, dk, namespaces, si)
	}

	if meta.FindStatusCondition(*dk.Conditions(), PullSecretConditionType) != nil {
		return cleanupPullSecrets(ctx, s.client, s.apiReader, namespaces, dk)
	}

	return nil
}

func (s *SecretGenerator) createSecretForNSlist(ctx context.Context, dk *dynakube.DynaKube, nsList []corev1.Namespace, si secretInfo) error {
	log := logd.FromContext(ctx)

	coreLabels := k8slabel.NewCoreLabels(dk.Name, k8slabel.WebhookComponentLabel)

	secret, err := k8ssecret.BuildForNamespace(si.name, "", si.data, k8ssecret.SetLabels(coreLabels.BuildLabels()), k8ssecret.SetType(si.secretType))
	if err != nil {
		k8sconditions.SetSecretGenFailed(dk.Conditions(), si.conditionType, err)

		return err
	}

	err = s.secrets.CreateOrUpdateForNamespaces(ctx, secret, nsList)
	if err != nil {
		k8sconditions.SetKubeAPIError(dk.Conditions(), si.conditionType, err)

		return err
	}

	log.Info("done updating init secrets")
	k8sconditions.SetSecretCreatedOrUpdated(dk.Conditions(), si.conditionType, si.name)

	return nil
}

func Cleanup(ctx context.Context, client client.Client, apiReader client.Reader, namespaces []corev1.Namespace, dk *dynakube.DynaKube) error {
	ctx, log := logd.NewFromContext(ctx, "bootstrapper-config")

	err := cleanupConfig(ctx, client, apiReader, namespaces, dk)
	if err != nil {
		log.Error(err, "failed to cleanup bootstrapper config secrets")

		return errors.WithStack(err)
	}

	err = cleanupCerts(ctx, client, apiReader, namespaces, dk)
	if err != nil {
		log.Error(err, "failed to cleanup bootstrapper certs secrets")

		return errors.WithStack(err)
	}

	err = cleanupPullSecrets(ctx, client, apiReader, namespaces, dk)
	if err != nil {
		log.Error(err, "failed to cleanup bootstrapper pull secrets")

		return errors.WithStack(err)
	}

	return nil
}

func cleanupConfig(ctx context.Context, client client.Client, apiReader client.Reader, namespaces []corev1.Namespace, dk *dynakube.DynaKube) error {
	log := logd.FromContext(ctx)

	defer meta.RemoveStatusCondition(dk.Conditions(), ConfigConditionType)

	nsList := make([]string, 0, len(namespaces))
	for _, ns := range namespaces {
		nsList = append(nsList, ns.Name)
	}

	secrets := k8ssecret.Query(client, apiReader)

	err := secrets.DeleteForNamespace(ctx, GetSourceConfigSecretName(dk.Name), dk.Namespace)
	if err != nil {
		log.Error(err, "failed to delete the source bootstrapper-config secret", "secretName", GetSourceConfigSecretName(dk.Name))
	}

	return secrets.DeleteForNamespaces(ctx, consts.BootstrapperInitSecretName, nsList)
}

func cleanupCerts(ctx context.Context, client client.Client, apiReader client.Reader, namespaces []corev1.Namespace, dk *dynakube.DynaKube) error {
	log := logd.FromContext(ctx)

	defer meta.RemoveStatusCondition(dk.Conditions(), CertsConditionType)

	nsList := make([]string, 0, len(namespaces))
	for _, ns := range namespaces {
		nsList = append(nsList, ns.Name)
	}

	secrets := k8ssecret.Query(client, apiReader)

	err := secrets.DeleteForNamespace(ctx, GetSourceCertsSecretName(dk.Name), dk.Namespace)
	if err != nil {
		log.Error(err, "failed to delete the source bootstrapper-certs secret", "secretName", GetSourceCertsSecretName(dk.Name))
	}

	return secrets.DeleteForNamespaces(ctx, consts.BootstrapperInitCertsSecretName, nsList)
}

func cleanupPullSecrets(ctx context.Context, client client.Client, apiReader client.Reader, namespaces []corev1.Namespace, dk *dynakube.DynaKube) error {
	log := logd.FromContext(ctx)

	defer meta.RemoveStatusCondition(dk.Conditions(), PullSecretConditionType)

	nsList := make([]string, 0, len(namespaces))
	for _, ns := range namespaces {
		nsList = append(nsList, ns.Name)
	}

	secrets := k8ssecret.Query(client, apiReader)

	err := secrets.DeleteForNamespace(ctx, GetSourcePullSecretName(dk.Name), dk.Namespace)
	if err != nil {
		log.Error(err, "failed to delete the source bootstrapper-pullsecret secret", "secretName", GetSourcePullSecretName(dk.Name))
	}

	return secrets.DeleteForNamespaces(ctx, consts.BootstrapperPullSecretName, nsList)
}

// generate gets the necessary info the create the init secret data
func (s *SecretGenerator) generateConfig(ctx context.Context, dk *dynakube.DynaKube) (map[string][]byte, map[string]string, error) {
	data := map[string][]byte{}
	annotations := map[string]string{}

	if NeedsDownloadConfig(dk) {
		downloadConfigBytes, err := s.prepareDownloadConfig(ctx, dk)
		if err != nil {
			return nil, nil, errors.WithStack(err)
		}

		data[download.InputFileName] = downloadConfigBytes
	}

	if dk.OneAgent().IsAppInjectionNeeded() {
		pmcSecret, err := s.preparePMC(ctx, dk)
		if err != nil {
			return nil, nil, errors.WithStack(err)
		}

		if len(pmcSecret) != 0 {
			data[pmc.InputFileName] = pmcSecret
		}

		if dk.FF().GetAgentInitialConnectRetry(ptr.Deref(dk.Spec.EnableIstio, false)) > -1 {
			initialConnectRetryMs := strconv.Itoa(dk.FF().GetAgentInitialConnectRetry(ptr.Deref(dk.Spec.EnableIstio, false)))
			data[curl.InputFileName] = []byte(initialConnectRetryMs)
		}
	}

	if NeedsPGC(dk) {
		if err := s.addPGC(ctx, dk, data, annotations); err != nil {
			return nil, nil, errors.WithStack(err)
		}
	}

	if dk.OneAgent().IsAppInjectionNeeded() || dk.MetadataEnrichment().IsEnabled() {
		endpointProperties, err := s.prepareEndpoints(ctx, dk)
		if err != nil {
			return nil, nil, errors.WithStack(err)
		}

		if len(endpointProperties) != 0 {
			data[endpoint.InputFileName] = []byte(endpointProperties)
		}
	}

	return data, annotations, nil
}

func NeedsDownloadConfig(dk *dynakube.DynaKube) bool {
	return dk.OneAgent().IsAppInjectionNeeded() && !dk.OneAgent().IsCSIAvailable() && dk.OneAgent().GetCodeModulesImage() == ""
}

func NeedsPGC(dk *dynakube.DynaKube) bool {
	return dk.OneAgent().IsAppInjectionNeeded() || dk.OneAgent().IsHostMonitoringMode()
}

// generateCerts gets the necessary info they create the init certs secret data
func (s *SecretGenerator) generateCerts(ctx context.Context, dk *dynakube.DynaKube) (map[string][]byte, error) {
	data := map[string][]byte{}

	var agCerts []byte

	if dk.ActiveGate().HasCaCertForOA() {
		var err error

		agCerts, err = dk.ActiveGateTLSCert(ctx, s.apiReader)
		if err != nil {
			k8sconditions.SetKubeAPIError(dk.Conditions(), CertsConditionType, err)

			return nil, errors.WithStack(err)
		}
	}

	if len(agCerts) != 0 {
		data[ca.AgCertsInputFile] = agCerts
	}

	trustedCAs, err := dk.TrustedCAs(ctx, s.apiReader)

	if len(trustedCAs) != 0 {
		data[ca.TrustedCertsInputFile] = trustedCAs
	}

	return data, err
}

func (s *SecretGenerator) prepareDownloadConfig(ctx context.Context, dk *dynakube.DynaKube) ([]byte, error) {
	var tokens corev1.Secret
	if err := s.client.Get(ctx, client.ObjectKey{Name: dk.Tokens(), Namespace: dk.Namespace}, &tokens); err != nil {
		k8sconditions.SetKubeAPIError(dk.Conditions(), ConfigConditionType, err)

		return nil, errors.WithMessage(err, "failed to query tokens")
	}

	downloadConfigJSON := download.Config{
		APIToken:      string(tokens.Data[token.APIKey]),
		NoProxy:       dk.FF().GetNoProxy(),
		NetworkZone:   dk.Spec.NetworkZone,
		HostGroup:     dk.OneAgent().GetHostGroup(),
		SkipCertCheck: ptr.Deref(dk.Spec.SkipCertCheck, false),
	}

	if dk.NeedsOneAgentProxy() {
		proxy, err := dk.Proxy(ctx, s.apiReader)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		downloadConfigJSON.Proxy = proxy
	}

	return json.Marshal(downloadConfigJSON)
}

// generatePullSecret reads custom pull secrets and combine them into one
func (s *SecretGenerator) generatePullSecret(ctx context.Context, dk *dynakube.DynaKube) (map[string][]byte, error) {
	data := map[string][]byte{}

	type dockerConfig struct {
		Auths map[string]json.RawMessage `json:"auths"`
	}

	merged := dockerConfig{Auths: map[string]json.RawMessage{}}

	// empty list is rejected by validator
	for _, secret := range dk.CustomPullSecretReferences() {
		var pullSecret corev1.Secret
		if err := s.client.Get(ctx, client.ObjectKey{Name: secret.Name, Namespace: dk.Namespace}, &pullSecret); err != nil {
			k8sconditions.SetKubeAPIError(dk.Conditions(), PullSecretConditionType, err)

			return nil, errors.WithMessage(err, fmt.Sprintf("failed to query %s secret", secret.Name))
		}

		raw, ok := pullSecret.Data[corev1.DockerConfigJsonKey]
		if !ok {
			return nil, errors.Errorf("secret %s has no %s key", secret.Name, corev1.DockerConfigJsonKey)
		}

		var cfg dockerConfig
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, errors.WithMessagef(err, "failed to parse %s of secret %s", corev1.DockerConfigJsonKey, secret.Name)
		}

		// later secret wins if a registry is duplicated
		maps.Copy(merged.Auths, cfg.Auths)
	}

	mergedJSON, err := json.Marshal(merged)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	data[corev1.DockerConfigJsonKey] = mergedJSON

	return data, nil
}
