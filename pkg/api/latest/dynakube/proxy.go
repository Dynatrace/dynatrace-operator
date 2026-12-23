// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package dynakube

import (
	"context"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	ProxyKey   = "proxy"
	NoProxyKey = "noProxy"
)

// ErrMissingProxyKey is returned when the secret referenced by spec.proxy.valueFrom has no proxy key.
var ErrMissingProxyKey = errors.New("missing proxy key")

func (dk *DynaKube) Proxy(ctx context.Context, kubeReader client.Reader) (string, error) {
	if dk.Spec.Proxy == nil {
		return "", nil
	}

	if dk.Spec.Proxy.Value != "" {
		return dk.Spec.Proxy.Value, nil
	} else if dk.Spec.Proxy.ValueFrom != "" {
		return dk.proxyURLFromUserSecret(ctx, kubeReader)
	}

	return "", nil
}

func (dk *DynaKube) HasProxy() bool {
	return dk.Spec.Proxy != nil && (dk.Spec.Proxy.Value != "" || dk.Spec.Proxy.ValueFrom != "")
}

func (dk *DynaKube) NeedsCustomNoProxy() bool {
	return dk.HasProxy() && dk.FF().GetNoProxy() != ""
}

func (dk *DynaKube) GetNoProxyHosts() []string {
	var hosts []string

	noProxyValue := dk.FF().GetNoProxy()
	for hostname := range strings.SplitSeq(noProxyValue, ",") {
		hostname = strings.TrimSpace(hostname)
		if hostname != "" {
			hosts = append(hosts, hostname)
		}
	}

	return hosts
}

func (dk *DynaKube) NeedsActiveGateProxy() bool {
	return !dk.FF().AGIgnoresProxy() && dk.HasProxy() && dk.ActiveGate().IsEnabled() //nolint:staticcheck
}

func (dk *DynaKube) NeedsOneAgentProxy() bool {
	return !dk.FF().OneAgentIgnoresProxy() && dk.HasProxy() //nolint:staticcheck
}

func (dk *DynaKube) proxyURLFromUserSecret(ctx context.Context, kubeReader client.Reader) (string, error) {
	secretName := dk.Spec.Proxy.ValueFrom

	var proxySecret corev1.Secret

	err := kubeReader.Get(ctx, client.ObjectKey{Name: secretName, Namespace: dk.Namespace}, &proxySecret)
	if err != nil {
		return "", fmt.Errorf("failed to get proxy from %s secret: %w", secretName, err)
	}

	proxy, hasKey := proxySecret.Data[ProxyKey]
	if !hasKey {
		return "", fmt.Errorf("%w %q in secret %q", ErrMissingProxyKey, ProxyKey, secretName)
	}

	return string(proxy), nil
}
