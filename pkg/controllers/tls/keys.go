// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package tls

// Data keys and file names for operator-managed TLS Secrets and ConfigMaps.
// The certificate and private key of a kubernetes.io/tls Secret use corev1.TLSCertKey and
// corev1.TLSPrivateKeyKey. Kubernetes has no constant for the CA key, so CAKey mirrors
// cert-manager's cmmeta.TLSCAKey.
const (
	// CAKey is the data key holding the PEM-encoded CA certificate.
	CAKey = "ca.crt"

	// CAPrivateKeyKey is the data key holding the PEM-encoded CA private key (operator-owned CA Secrets only).
	CAPrivateKeyKey = "ca.key"

	// CAOldKey is the data key holding the previous CA certificate during rotation.
	CAOldKey = "ca.crt.old"

	// TrustedCAsFileName is the file name under which a trusted CA bundle is mounted into operand pods.
	TrustedCAsFileName = "rootca.pem"
)
