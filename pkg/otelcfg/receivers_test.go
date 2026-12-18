// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package otelcfg

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReceiverConfig(t *testing.T) {
	const endpoint = "${env:MY_POD_IP}:4318"

	tests := []struct {
		name string
		opts ReceiverOpts
		want map[string]any
	}{
		{
			name: "no options means plain",
			want: map[string]any{"endpoint": endpoint},
		},
		{
			name: "client CA alone does not enable TLS",
			opts: ReceiverOpts{ClientCAFile: "/tls/ca.crt"},
			want: map[string]any{"endpoint": endpoint},
		},
		{
			name: "reload interval alone does not enable TLS",
			opts: ReceiverOpts{ReloadInterval: "1h"},
			want: map[string]any{"endpoint": endpoint},
		},
		{
			name: "cert and key",
			opts: ReceiverOpts{CertFile: "/tls/tls.crt", KeyFile: "/tls/tls.key"},
			want: map[string]any{
				"endpoint": endpoint,
				"tls":      map[string]any{"cert_file": "/tls/tls.crt", "key_file": "/tls/tls.key"},
			},
		},
		{
			name: "cert without key has no empty key_file",
			opts: ReceiverOpts{CertFile: "/tls/tls.crt"},
			want: map[string]any{
				"endpoint": endpoint,
				"tls":      map[string]any{"cert_file": "/tls/tls.crt"},
			},
		},
		{
			name: "key without cert has no empty cert_file",
			opts: ReceiverOpts{KeyFile: "/tls/tls.key"},
			want: map[string]any{
				"endpoint": endpoint,
				"tls":      map[string]any{"key_file": "/tls/tls.key"},
			},
		},
		{
			name: "no empty reload interval",
			opts: ReceiverOpts{CertFile: "/tls/tls.crt", KeyFile: "/tls/tls.key", ReloadInterval: ""},
			want: map[string]any{
				"endpoint": endpoint,
				"tls":      map[string]any{"cert_file": "/tls/tls.crt", "key_file": "/tls/tls.key"},
			},
		},
		{
			name: "mTLS with reload",
			opts: ReceiverOpts{CertFile: "/tls/tls.crt", KeyFile: "/tls/tls.key", ReloadInterval: "1h", ClientCAFile: "/tls/ca.crt"},
			want: map[string]any{
				"endpoint": endpoint,
				"tls": map[string]any{
					"cert_file":             "/tls/tls.crt",
					"key_file":              "/tls/tls.key",
					"reload_interval":       "1h",
					"client_ca_file":        "/tls/ca.crt",
					"client_ca_file_reload": true,
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, receiverConfig(OTLPReceiverHTTPPort, tt.opts))
		})
	}
}

func TestNewTelemetryTLS(t *testing.T) {
	tls := NewTelemetryTLS("/tls/auto", "ca.crt")

	assert.Equal(t, TelemetryTLS{
		CAFile:   "/tls/auto/ca.crt",
		CertFile: "/tls/auto/tls.crt",
		KeyFile:  "/tls/auto/tls.key",
	}, tls)
}
