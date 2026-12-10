// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package tls

import (
	cryptotls "crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// TestMutualTLS proves that the certificates of EnsureServerCertSecret and EnsureClientCertSecret work together in an
// mTLS handshake, the way the target allocator and the gateway verify the scraper.
func TestMutualTLS(t *testing.T) {
	issuer, clt := setupIssuer(t)
	owner := newOwner()

	_, err := issuer.EnsureServerCertSecret(t.Context(), owner, "server")
	require.NoError(t, err)
	_, err = issuer.EnsureClientCertSecret(t.Context(), owner, "client")
	require.NoError(t, err)

	serverCert, caPool := loadKeyPair(t, clt, "server")
	clientCert, _ := loadKeyPair(t, clt, "client")

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	srv.TLS = &cryptotls.Config{
		Certificates: []cryptotls.Certificate{serverCert},
		ClientCAs:    caPool,
		ClientAuth:   cryptotls.RequireAndVerifyClientCert,
		MinVersion:   cryptotls.VersionTLS12,
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	get := func(certs ...cryptotls.Certificate) error {
		httpClient := &http.Client{Transport: &http.Transport{TLSClientConfig: &cryptotls.Config{
			RootCAs:      caPool,
			ServerName:   serviceName + "." + ownerNamespace,
			Certificates: certs,
			MinVersion:   cryptotls.VersionTLS12,
		}}}

		resp, err := httpClient.Get(srv.URL)
		if err == nil {
			resp.Body.Close()
		}

		return err
	}

	require.NoError(t, get(clientCert), "a client certificate signed by the operator root CA is accepted")
	require.Error(t, get(), "a client without a certificate is rejected")
	require.Error(t, get(serverCert), "a server certificate is not valid for client authentication")
}

func loadKeyPair(t *testing.T, clt client.Client, name string) (cryptotls.Certificate, *x509.CertPool) {
	t.Helper()

	secret := &corev1.Secret{}
	require.NoError(t, clt.Get(t.Context(), client.ObjectKey{Name: name, Namespace: ownerNamespace}, secret))

	cert, err := cryptotls.X509KeyPair(secret.Data[corev1.TLSCertKey], secret.Data[corev1.TLSPrivateKeyKey])
	require.NoError(t, err)

	pool := x509.NewCertPool()
	assert.True(t, pool.AppendCertsFromPEM(secret.Data[CACertKey]))

	return cert, pool
}
