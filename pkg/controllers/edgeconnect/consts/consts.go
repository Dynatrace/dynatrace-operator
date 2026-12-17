// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package consts

import (
	"github.com/Dynatrace/dynatrace-operator/pkg/api"
	corev1 "k8s.io/api/core/v1"
)

const (
	EdgeConnectAnnotationSecretHash    = api.InternalFlagPrefix + "secret-hash"
	EdgeConnectAnnotationTrustedCAHash = api.InternalFlagPrefix + "trusted-ca-hash"
	EdgeConnectUserProvisioned         = "user-provisioned"
	EdgeConnectContainerName           = "edge-connect"
	EdgeConnectMountPath               = "/etc/edge_connect_certs"
	EdgeConnectCustomCertificateName   = "certificate.pem"
	EdgeConnectCustomCAVolumeName      = "ca-certs"
	EdgeConnectConfigFileName          = "edgeConnect.yaml"
	EdgeConnectConfigPath              = "/" + EdgeConnectConfigFileName
	EdgeConnectConfigVolumeMountName   = "ec-vm"
	EdgeConnectSecretSuffix            = "ec-yaml"
	EdgeConnectServiceAccountCAPath    = "/var/run/secrets/kubernetes.io/serviceaccount/" + corev1.ServiceAccountRootCAKey

	KeyEdgeConnectOauthClientID     = "oauth-client-id"
	KeyEdgeConnectOauthClientSecret = "oauth-client-secret"
	KeyEdgeConnectOauthResource     = "oauth-client-resource"
	KeyEdgeConnectID                = "id"

	// SecretConfigConditionType identifies the secret config condition.
	SecretConfigConditionType = "SecretConfigConditionType"
)
