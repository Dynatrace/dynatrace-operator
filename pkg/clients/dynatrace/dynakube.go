// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package dynatrace

import (
	"context"
	"crypto/x509"
	"fmt"
	"time"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ErrInvalidTrustedCAs is returned when the configmap referenced by spec.trustedCAs is missing or has no PEM certificate in its certs key.
var ErrInvalidTrustedCAs = errors.New("invalid trustedCAs")

// ErrGetTrustedCAs is returned when the configmap referenced by spec.trustedCAs could not be read, e.g. RBAC or API server errors.
var ErrGetTrustedCAs = errors.New("failed to get trustedCAs configmap")

type ClientFactory func(ctx context.Context, apiReader client.Reader, dk *dynakube.DynaKube, apiToken, userAgentSuffix string, clientConnectionTimeout time.Duration) (*Client, error)

// NewClientFromDynakube creates a new Dynatrace dtClient using the provided DynaKube configuration and API token.
func NewClientFromDynakube(ctx context.Context, apiReader client.Reader, dk *dynakube.DynaKube, apiToken, userAgentSuffix string, clientConnectionTimeout time.Duration) (*Client, error) {
	opts, err := optionsFromDynakube(ctx, apiReader, dk, apiToken, userAgentSuffix, clientConnectionTimeout)
	if err != nil {
		return nil, err
	}

	return NewClient(opts...)
}

func optionsFromDynakube(ctx context.Context, apiReader client.Reader, dk *dynakube.DynaKube, apiToken, userAgentSuffix string, clientConnectionTimeout time.Duration) ([]Option, error) {
	options := []Option{
		WithBaseURL(dk.APIURL()),
		WithAPIToken(apiToken),
		WithSkipCertificateValidation(ptr.Deref(dk.Spec.SkipCertCheck, false)),
		WithUserAgentSuffix(userAgentSuffix),
		WithCacheTTL(dk.APIRequestThreshold()),
		WithConnectionTimeout(clientConnectionTimeout),
	}

	if dk.Spec.NetworkZone != "" {
		options = append(options, WithNetworkZone(dk.Spec.NetworkZone))
	}

	if dk.OneAgent().GetHostGroup() != "" {
		options = append(options, WithHostGroup(dk.OneAgent().GetHostGroup()))
	}

	if dk.Spec.TrustedCAs != "" {
		certs := &corev1.ConfigMap{}
		if err := apiReader.Get(ctx, client.ObjectKey{Namespace: dk.Namespace, Name: dk.Spec.TrustedCAs}, certs); err != nil {
			if k8serrors.IsNotFound(err) {
				return nil, fmt.Errorf("%w: %w", ErrInvalidTrustedCAs, err)
			}

			return nil, fmt.Errorf("%w %q: %w", ErrGetTrustedCAs, dk.Spec.TrustedCAs, err)
		}

		certsPEM := []byte(certs.Data[dynakube.TrustedCAKey])
		if !x509.NewCertPool().AppendCertsFromPEM(certsPEM) {
			return nil, fmt.Errorf("%w: no PEM encoded certificate found in key %q of configmap %q", ErrInvalidTrustedCAs, dynakube.TrustedCAKey, dk.Spec.TrustedCAs)
		}

		options = append(options, WithCerts(certsPEM))
	}

	if dk.HasProxy() {
		proxyURL, err := dk.Proxy(ctx, apiReader)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		options = append(options, WithProxy(proxyURL, dk.FF().GetNoProxy()))
	}

	return options, nil
}
