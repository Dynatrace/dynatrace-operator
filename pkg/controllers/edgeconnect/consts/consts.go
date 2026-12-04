// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package consts

import "github.com/Dynatrace/dynatrace-operator/pkg/api"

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
	EdgeConnectCAConfigMapKey          = "certs"
	EdgeConnectServiceAccountCAPath    = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"

	KeyEdgeConnectOauthClientID     = "oauth-client-id"
	KeyEdgeConnectOauthClientSecret = "oauth-client-secret"
	KeyEdgeConnectOauthResource     = "oauth-client-resource"
	KeyEdgeConnectID                = "id"

	// SecretConfigConditionType identifies the secret config condition.
	SecretConfigConditionType = "SecretConfigConditionType"
)
