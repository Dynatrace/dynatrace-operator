// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package dynakube

import (
	"context"

	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	// TrustedCAKey is the data key of the user-provided trusted CAs ConfigMap (spec.trustedCAs).
	TrustedCAKey = "certs"

	// TLSServerCrtDataName is the legacy ActiveGate TLS Secret data key (spec.activeGate.tlsSecretName).
	// Prefer corev1.TLSCertKey; this key is kept for backward compatibility with user-provided Secrets.
	TLSServerCrtDataName = "server.crt"
)

func (dk *DynaKube) TrustedCAs(ctx context.Context, kubeReader client.Reader) ([]byte, error) {
	configName := dk.Spec.TrustedCAs
	if configName != "" {
		var caConfigMap corev1.ConfigMap

		err := kubeReader.Get(ctx, client.ObjectKey{Name: configName, Namespace: dk.Namespace}, &caConfigMap)
		if err != nil {
			return nil, errors.WithMessagef(err, "failed to get trustedCa from %s configmap", configName)
		}

		return []byte(caConfigMap.Data[TrustedCAKey]), nil
	}

	return nil, nil
}

func (dk *DynaKube) ActiveGateTLSCert(ctx context.Context, kubeReader client.Reader) ([]byte, error) {
	tlsSecretData, err := dk.ActiveGateTLSData(ctx, kubeReader)

	if err != nil {
		return nil, err
	}

	// first check if the tls.crt key is available
	if tlsCertKey, ok := tlsSecretData[corev1.TLSCertKey]; ok {
		return tlsCertKey, nil
	}

	// use server.crt as fallback for older secrets
	if tlsCertKey, ok := tlsSecretData[TLSServerCrtDataName]; ok {
		return tlsCertKey, nil
	}

	return nil, nil
}

func (dk *DynaKube) ActiveGateTLSData(ctx context.Context, kubeReader client.Reader) (map[string][]byte, error) {
	if dk.ActiveGate().HasCaCert() {
		secretName := dk.ActiveGate().GetTLSSecretName()

		var tlsSecret corev1.Secret

		err := kubeReader.Get(ctx, client.ObjectKey{Name: secretName, Namespace: dk.Namespace}, &tlsSecret)
		if err != nil {
			return nil, errors.WithMessagef(err, "failed to get activeGate tls data from %s secret", secretName)
		}

		return tlsSecret.Data, nil
	}

	return map[string][]byte{}, nil
}
