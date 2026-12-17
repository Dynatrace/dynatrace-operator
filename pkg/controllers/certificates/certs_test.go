// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package certificates

import (
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"

	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
)

const (
	testRenewalThreshold   = 12 * time.Hour
	testServerCertDuration = 7 * 24 * time.Hour
	testRootCertDuration   = 365 * 24 * time.Hour
)

func TestCertsValidation(t *testing.T) {
	now, _ := time.Parse(time.RFC3339, "2018-01-10T00:00:00Z")
	domain := "dynatrace-oneagent-webhook.webhook.svc"
	firstCerts := Certs{
		Domain:             domain,
		Now:                now,
		RenewalThreshold:   testRenewalThreshold,
		ServerCertDuration: testServerCertDuration,
		RootCertDuration:   testRootCertDuration,
	}

	require.NoError(t, firstCerts.ValidateCerts(t.Context()))
	require.Len(t, firstCerts.Data, 5)
	requireValidCerts(t, domain, now.Add(5*time.Minute), firstCerts.Data[tls.CAKey], firstCerts.Data[corev1.TLSCertKey])

	t.Run("up-to-date certs", func(t *testing.T) {
		newTime := now.Add(5 * time.Minute)

		newCerts := Certs{Domain: domain, SrcData: firstCerts.Data, Now: newTime, RenewalThreshold: testRenewalThreshold, ServerCertDuration: testServerCertDuration, RootCertDuration: testRootCertDuration}
		require.NoError(t, newCerts.ValidateCerts(t.Context()))
		requireValidCerts(t, domain, newTime, newCerts.Data[tls.CAKey], newCerts.Data[corev1.TLSCertKey])

		// No changes should have been applied.
		assert.Equal(t, string(firstCerts.Data[tls.CAKey]), string(newCerts.Data[tls.CAKey]))
		assert.Empty(t, string(firstCerts.Data[tls.CAOldKey]))
		assert.Equal(t, string(firstCerts.Data[tls.CAPrivateKeyKey]), string(newCerts.Data[tls.CAPrivateKeyKey]))
		assert.Equal(t, string(firstCerts.Data[corev1.TLSCertKey]), string(newCerts.Data[corev1.TLSCertKey]))
		assert.Equal(t, string(firstCerts.Data[corev1.TLSPrivateKeyKey]), string(newCerts.Data[corev1.TLSPrivateKeyKey]))
	})

	t.Run("outdated server certs", func(t *testing.T) {
		newTime := now.Add((6*24 + 22) * time.Hour) // 6d22h — within renewal threshold of 7d server cert

		newCerts := Certs{Domain: domain, SrcData: firstCerts.Data, Now: newTime, RenewalThreshold: testRenewalThreshold, ServerCertDuration: testServerCertDuration, RootCertDuration: testRootCertDuration}
		require.NoError(t, newCerts.ValidateCerts(t.Context()))
		requireValidCerts(t, domain, newTime, newCerts.Data[tls.CAKey], newCerts.Data[corev1.TLSCertKey])

		// Server certificates should have been updated.
		assert.Equal(t, string(firstCerts.Data[tls.CAKey]), string(newCerts.Data[tls.CAKey]))
		assert.Empty(t, string(firstCerts.Data[tls.CAOldKey]))
		assert.Equal(t, string(firstCerts.Data[tls.CAPrivateKeyKey]), string(newCerts.Data[tls.CAPrivateKeyKey]))
		assert.NotEqual(t, string(firstCerts.Data[corev1.TLSCertKey]), string(newCerts.Data[corev1.TLSCertKey]))
		assert.NotEqual(t, string(firstCerts.Data[corev1.TLSPrivateKeyKey]), string(newCerts.Data[corev1.TLSPrivateKeyKey]))
	})

	t.Run("outdated root certs", func(t *testing.T) {
		newTime := now.Add((364*24 + 22) * time.Hour) // 364d22h — within renewal threshold of 365d root cert

		newCerts := Certs{Domain: domain, SrcData: firstCerts.Data, Now: newTime, RenewalThreshold: testRenewalThreshold, ServerCertDuration: testServerCertDuration, RootCertDuration: testRootCertDuration}
		require.NoError(t, newCerts.ValidateCerts(t.Context()))
		requireValidCerts(t, domain, newTime, newCerts.Data[tls.CAKey], newCerts.Data[corev1.TLSCertKey])

		// Server certificates should have been updated.
		assert.Equal(t, string(firstCerts.Data[tls.CAKey]), string(newCerts.Data[tls.CAOldKey]))
		assert.NotEqual(t, string(firstCerts.Data[tls.CAKey]), string(newCerts.Data[tls.CAKey]))
		assert.NotEqual(t, string(firstCerts.Data[tls.CAPrivateKeyKey]), string(newCerts.Data[tls.CAPrivateKeyKey]))
		assert.NotEqual(t, string(firstCerts.Data[corev1.TLSCertKey]), string(newCerts.Data[corev1.TLSCertKey]))
		assert.NotEqual(t, string(firstCerts.Data[corev1.TLSPrivateKeyKey]), string(newCerts.Data[corev1.TLSPrivateKeyKey]))
	})
}

func requireValidCerts(t *testing.T, domain string, now time.Time, caCert, tlsCert []byte) {
	caCerts := x509.NewCertPool()
	require.True(t, caCerts.AppendCertsFromPEM(caCert))

	block, _ := pem.Decode(tlsCert)
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)

	_, err = cert.Verify(x509.VerifyOptions{DNSName: domain, CurrentTime: now, Roots: caCerts})
	require.NoError(t, err)
}
