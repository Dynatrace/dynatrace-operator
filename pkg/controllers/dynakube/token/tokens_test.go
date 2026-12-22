// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package token

import (
	"context"
	"errors"
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/activegate"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/kubemon"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/logmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/metadataenrichment"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/otlp"
	tokenclient "github.com/Dynatrace/dynatrace-operator/pkg/clients/dynatrace/token"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/dttoken"
	tokenclientmock "github.com/Dynatrace/dynatrace-operator/test/mocks/pkg/clients/dynatrace/token"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

var anyCtx = mock.MatchedBy(func(context.Context) bool { return true })

func getAllScopesForAPIToken() []string {
	return []string{
		tokenclient.ScopeDataExport,
		tokenclient.ScopeSettingsRead,
		tokenclient.ScopeSettingsWrite,
		tokenclient.ScopeActiveGateTokenCreate,
		tokenclient.ScopeInstallerDownload,
	}
}

func getAllScopesForDataIngest() []string {
	return []string{
		tokenclient.ScopeMetricsIngest,
	}
}

func getAllScopesForTelemetryIngest() []string {
	return []string{
		tokenclient.ScopeMetricsIngest,
		tokenclient.ScopeOpenTelemetryTraceIngest,
		tokenclient.ScopeLogsIngest,
	}
}

func getAllScopesForOTLPExporter() []string {
	return []string{
		tokenclient.ScopeMetricsIngest,
		tokenclient.ScopeOpenTelemetryTraceIngest,
		tokenclient.ScopeLogsIngest,
	}
}

func TestTokens(t *testing.T) {
	const (
		fakeTokenNoPermissions                 = "no-permissions"
		fakeTokenAllAPITokenPermissions        = "all-permissions"
		fakeTokenAllDataIngestPermissions      = "all-data-ingest-permissions"
		fakeTokenAllOTLPExporterPermissions    = "all-otlp-exporter-permissions"
		fakeTokenAllTelemetryIngestPermissions = "all-telemetry-ingest-permissions"
	)

	scopesByToken := map[string][]string{
		fakeTokenNoPermissions:                 {},
		fakeTokenAllAPITokenPermissions:        getAllScopesForAPIToken(),
		fakeTokenAllDataIngestPermissions:      getAllScopesForDataIngest(),
		fakeTokenAllOTLPExporterPermissions:    getAllScopesForOTLPExporter(),
		fakeTokenAllTelemetryIngestPermissions: getAllScopesForTelemetryIngest(),
	}

	// createFakeClient provisions GetScopes only for the tokens the test case actually verifies,
	// so every expectation is exercised exactly once.
	createFakeClient := func(t *testing.T, usedTokens ...string) *tokenclientmock.Client {
		t.Helper()

		mockedTokenClient := tokenclientmock.NewClient(t)
		for _, usedToken := range usedTokens {
			mockedTokenClient.EXPECT().GetScopes(anyCtx, usedToken).Return(scopesByToken[usedToken], nil).Once()
		}

		return mockedTokenClient
	}

	enableKubernetesMonitoringAndMetricsIngest := func(dk *dynakube.DynaKube) *dynakube.DynaKube {
		dk.Spec.ActiveGate.Capabilities = []activegate.CapabilityDisplayName{
			activegate.KubeMonCapability.DisplayName,
			activegate.MetricsIngestCapability.DisplayName,
		}

		return dk
	}

	t.Run("empty dynakube, all permissions in api token => should work", func(t *testing.T) {
		tokens := Tokens{
			APIKey: new(newToken(APIKey, fakeTokenAllAPITokenPermissions)),
		}
		tokens = tokens.AddFeatureScopesToTokens()
		_, err := tokens.VerifyScopes(t.Context(), createFakeClient(t, fakeTokenAllAPITokenPermissions), &dynakube.DynaKube{})

		assert.Len(t, tokens.APIToken().Features, 10)
		assert.Empty(t, tokens.DataIngestToken().Features)
		assert.NoError(t, err)
	})
	t.Run("activegate enabled dynakube, no permissions in api token => fail", func(t *testing.T) {
		dk := &dynakube.DynaKube{}
		dk.Spec.ActiveGate.Capabilities = []activegate.CapabilityDisplayName{
			activegate.KubeMonCapability.DisplayName,
		}

		tokens := Tokens{
			APIKey: new(newToken(APIKey, fakeTokenNoPermissions)),
		}
		tokens = tokens.AddFeatureScopesToTokens()
		_, err := tokens.VerifyScopes(t.Context(), createFakeClient(t, fakeTokenNoPermissions), dk)

		assert.Len(t, tokens.APIToken().Features, 10)
		assert.Empty(t, tokens.DataIngestToken().Features)
		assert.Equal(t, []string{"DataExport", "InstallerDownload", "activeGateTokenManagement.create"}, GetMissingScopes(err))
		assert.EqualError(t, err, "token 'apiToken' has scope errors: [feature 'Access problem and event feed, metrics, and topology' is missing scope 'DataExport' feature 'Automatic ActiveGate Token Creation' is missing scope 'activeGateTokenManagement.create' feature 'Download Installer' is missing scope 'InstallerDownload']")
	})
	t.Run("data ingest enabled => dataingest token missing rights => fail", func(t *testing.T) {
		dk := &dynakube.DynaKube{}
		enableKubernetesMonitoringAndMetricsIngest(dk)

		tokens := Tokens{
			APIKey:        new(newToken(APIKey, fakeTokenAllAPITokenPermissions)),
			DataIngestKey: new(newToken(DataIngestKey, fakeTokenNoPermissions)),
		}
		tokens = tokens.AddFeatureScopesToTokens()
		_, err := tokens.VerifyScopes(t.Context(), createFakeClient(t, fakeTokenAllAPITokenPermissions, fakeTokenNoPermissions), dk)

		assert.Len(t, tokens.APIToken().Features, 10)
		assert.Len(t, tokens.DataIngestToken().Features, 8)
		assert.Equal(t, []string{"metrics.ingest"}, GetMissingScopes(err))
		assert.EqualError(t, err, "token 'dataIngestToken' has scope errors: [feature 'Data Ingest' is missing scope 'metrics.ingest']")
	})
	t.Run("data ingest enabled => dataingest token has rights => success", func(t *testing.T) {
		tokens := Tokens{
			APIKey:        new(newToken(APIKey, fakeTokenAllAPITokenPermissions)),
			DataIngestKey: new(newToken(DataIngestKey, fakeTokenAllDataIngestPermissions)),
		}
		tokens = tokens.AddFeatureScopesToTokens()
		_, err := tokens.VerifyScopes(t.Context(), createFakeClient(t, fakeTokenAllAPITokenPermissions, fakeTokenAllDataIngestPermissions), &dynakube.DynaKube{})

		assert.Len(t, tokens.APIToken().Features, 10)
		assert.Len(t, tokens.DataIngestToken().Features, 8)
		assert.NoError(t, err)
	})
	t.Run("otlp exporter configuration enabled => dataingest token missing rights => fail", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				OTLPExporterConfiguration: &otlp.ExporterConfigurationSpec{
					Signals: otlp.SignalConfiguration{
						Traces:  &otlp.TracesSignal{},
						Metrics: &otlp.MetricsSignal{},
						Logs:    &otlp.LogsSignal{},
					},
				},
			},
		}

		tokens := Tokens{
			APIKey:        new(newToken(APIKey, fakeTokenAllAPITokenPermissions)),
			DataIngestKey: new(newToken(DataIngestKey, fakeTokenNoPermissions)),
		}
		tokens = tokens.AddFeatureScopesToTokens()
		_, err := tokens.VerifyScopes(t.Context(), createFakeClient(t, fakeTokenAllAPITokenPermissions, fakeTokenNoPermissions), dk)

		assert.Len(t, tokens.APIToken().Features, 10)
		assert.Len(t, tokens.DataIngestToken().Features, 8)
		assert.Equal(t, []string{"logs.ingest", "metrics.ingest", "openTelemetryTrace.ingest"}, GetMissingScopes(err))
		assert.EqualError(t, err, "token 'dataIngestToken' has scope errors: [feature 'OTLP trace exporter configuration' is missing scope 'openTelemetryTrace.ingest' feature 'OTLP logs exporter configuration' is missing scope 'logs.ingest' feature 'OTLP metrics exporter configuration' is missing scope 'metrics.ingest']")
	})
	t.Run("otlp exporter configuration enabled => dataingest token has rights => success", func(t *testing.T) {
		dk := &dynakube.DynaKube{
			Spec: dynakube.DynaKubeSpec{
				OTLPExporterConfiguration: &otlp.ExporterConfigurationSpec{
					Signals: otlp.SignalConfiguration{
						Traces:  &otlp.TracesSignal{},
						Metrics: &otlp.MetricsSignal{},
						Logs:    &otlp.LogsSignal{},
					},
				},
			},
		}

		tokens := Tokens{
			APIKey:        new(newToken(APIKey, fakeTokenAllAPITokenPermissions)),
			DataIngestKey: new(newToken(DataIngestKey, fakeTokenAllOTLPExporterPermissions)),
		}
		tokens = tokens.AddFeatureScopesToTokens()
		_, err := tokens.VerifyScopes(t.Context(), createFakeClient(t, fakeTokenAllAPITokenPermissions, fakeTokenAllOTLPExporterPermissions), dk)

		assert.Len(t, tokens.APIToken().Features, 10)
		assert.Len(t, tokens.DataIngestToken().Features, 8)
		assert.NoError(t, err)
	})
}

func TestTokens_VerifyScopes(t *testing.T) {
	type testCase struct {
		title            string
		dk               *dynakube.DynaKube
		availableScopes  []string
		expectedOptional map[string]OptionalScope
		shouldError      bool
	}

	cases := []testCase{
		{
			title: "kubernetes-monitoring enabled - all scopes present",
			dk: &dynakube.DynaKube{
				Annotations: map[string]string{
					"feature.dynatrace.com/automatic-kubernetes-api-monitoring": "true",
				},
				Spec: dynakube.DynaKubeSpec{
					ActiveGate: activegate.Spec{
						Capabilities: []activegate.CapabilityDisplayName{
							activegate.KubeMonCapability.DisplayName,
						},
					},
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeSettingsRead,
				tokenclient.ScopeSettingsWrite,
				tokenclient.ScopeInstallerDownload, // TODO: is this really necessary? I think this is only needed in case of appmon (when we download the zip)
				tokenclient.ScopeActiveGateTokenCreate,
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: true, Requested: true},
				tokenclient.ScopeSettingsWrite: {Available: true, Requested: true},
			},
			shouldError: false,
		},
		{
			title: "kubernetes-monitoring enabled - required scopes missing",
			dk: &dynakube.DynaKube{
				Annotations: map[string]string{
					"feature.dynatrace.com/automatic-kubernetes-api-monitoring": "true",
				},
				Spec: dynakube.DynaKubeSpec{
					ActiveGate: activegate.Spec{
						Capabilities: []activegate.CapabilityDisplayName{
							activegate.KubeMonCapability.DisplayName,
						},
					},
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeSettingsRead,
				tokenclient.ScopeSettingsWrite,
				tokenclient.ScopeInstallerDownload, // TODO: is this really necessary? I think this is only needed in case of appmon (when we download the zip)
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: true, Requested: true},
				tokenclient.ScopeSettingsWrite: {Available: true, Requested: true},
			},
			shouldError: true,
		},
		{
			title: "kubernetes-monitoring enabled - optional scopes missing",
			dk: &dynakube.DynaKube{
				Annotations: map[string]string{
					"feature.dynatrace.com/automatic-kubernetes-api-monitoring": "true",
				},
				Spec: dynakube.DynaKubeSpec{
					ActiveGate: activegate.Spec{
						Capabilities: []activegate.CapabilityDisplayName{
							activegate.KubeMonCapability.DisplayName,
						},
					},
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeActiveGateTokenCreate,
				tokenclient.ScopeInstallerDownload, // TODO: is this really necessary? I think this is only needed in case of appmon (when we download the zip)
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: false, Requested: true},
				tokenclient.ScopeSettingsWrite: {Available: false, Requested: true},
			},
			shouldError: false,
		},
		{
			title: "kubernetesMonitoring operand with registration enabled, optional scopes present",
			dk: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					KubernetesMonitoring: &kubemon.Spec{
						Registration: &kubemon.Registration{},
					},
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeSettingsRead,
				tokenclient.ScopeSettingsWrite,
				tokenclient.ScopeInstallerDownload,
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: true, Requested: true},
				tokenclient.ScopeSettingsWrite: {Available: true, Requested: true},
			},
			shouldError: false,
		},
		{
			title: "kubernetesMonitoring operand without registration, optional scopes missing",
			dk: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					KubernetesMonitoring: &kubemon.Spec{},
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeInstallerDownload,
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: false, Requested: false},
				tokenclient.ScopeSettingsWrite: {Available: false, Requested: false},
			},
			shouldError: false,
		},
		{
			title: "kubernetesMonitoring operand without registration, optional scopes present",
			dk: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					KubernetesMonitoring: &kubemon.Spec{},
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeSettingsRead,
				tokenclient.ScopeSettingsWrite,
				tokenclient.ScopeInstallerDownload,
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: true, Requested: false},
				tokenclient.ScopeSettingsWrite: {Available: true, Requested: false},
			},
			shouldError: false,
		},
		{
			title: "metadataEnrichment - all scopes present",
			dk: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					MetadataEnrichment: metadataenrichment.Spec{
						Enabled: new(true),
					},
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeSettingsRead,
				tokenclient.ScopeInstallerDownload, // TODO: is this really necessary? I think this is only needed in case of appmon (when we download the zip)
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: true, Requested: true},
				tokenclient.ScopeSettingsWrite: {Available: false, Requested: false},
			},
			shouldError: false,
		},
		{
			title: "metadataEnrichment - required scopes missing", // TODO: related to the other TODOS, this test is a bit "incorrect", as metadataEnrichment doesn't really have required scopes
			dk: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					MetadataEnrichment: metadataenrichment.Spec{
						Enabled: new(true),
					},
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeSettingsRead,
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: true, Requested: true},
				tokenclient.ScopeSettingsWrite: {Available: false, Requested: false},
			},
			shouldError: true,
		},
		{
			title: "metadataEnrichment - optional scopes missing",
			dk: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					MetadataEnrichment: metadataenrichment.Spec{
						Enabled: new(true),
					},
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeInstallerDownload, // TODO: is this really necessary? I think this is only needed in case of appmon (when we download the zip)
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: false, Requested: true},
				tokenclient.ScopeSettingsWrite: {Available: false, Requested: false},
			},
			shouldError: false,
		},
		{
			title: "logMonitoring enabled - optional scopes present",
			dk: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					LogMonitoring: &logmonitoring.Spec{},
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeSettingsRead,
				tokenclient.ScopeSettingsWrite,
				tokenclient.ScopeInstallerDownload, // TODO: is this really necessary? I think this is only needed in case of appmon (when we download the zip)
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: true, Requested: true},
				tokenclient.ScopeSettingsWrite: {Available: true, Requested: true},
			},
			shouldError: false,
		},
		{
			title: "logMonitoring enabled - optional scopes missing",
			dk: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					LogMonitoring: &logmonitoring.Spec{},
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeInstallerDownload, // TODO: is this really necessary? I think this is only needed in case of appmon (when we download the zip)
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: false, Requested: true},
				tokenclient.ScopeSettingsWrite: {Available: false, Requested: true},
			},
			shouldError: false,
		},
		{
			title: "operator-managed networkZone - optional scopes present",
			dk: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					OperatorManagedNetworkZone: &dynakube.OperatorManagedNetworkZone{
						ID:           "test-nz",
						FallbackMode: dynakube.NZFallbackModeAny,
					},
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeInstallerDownload,
				tokenclient.ScopeSettingsRead,
				tokenclient.ScopeSettingsWrite,
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: true, Requested: true},
				tokenclient.ScopeSettingsWrite: {Available: true, Requested: true},
			},
			shouldError: false,
		},
		{
			title: "operator-managed networkZone - optional scopes missing",
			dk: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					OperatorManagedNetworkZone: &dynakube.OperatorManagedNetworkZone{
						ID:           "test-nz",
						FallbackMode: dynakube.NZFallbackModeAny,
					},
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeInstallerDownload,
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: false, Requested: true},
				tokenclient.ScopeSettingsWrite: {Available: false, Requested: true},
			},
			shouldError: false,
		},
		{
			title: "user-managed networkZone - optional scopes not requested",
			dk: &dynakube.DynaKube{
				Spec: dynakube.DynaKubeSpec{
					NetworkZone: "test-nz",
				},
			},
			availableScopes: []string{
				tokenclient.ScopeDataExport,
				tokenclient.ScopeInstallerDownload,
			},
			expectedOptional: map[string]OptionalScope{
				tokenclient.ScopeSettingsRead:  {Available: false, Requested: false},
				tokenclient.ScopeSettingsWrite: {Available: false, Requested: false},
			},
			shouldError: false,
		},
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			tokenValue := "test-token"
			mockedTokenClient := tokenclientmock.NewClient(t)
			mockedTokenClient.EXPECT().GetScopes(anyCtx, tokenValue).Return(c.availableScopes, nil).Once()

			tokens := Tokens{
				APIKey: new(newToken(APIKey, tokenValue)),
			}
			tokens = tokens.AddFeatureScopesToTokens()
			optionalScopes, err := tokens.VerifyScopes(t.Context(), mockedTokenClient, c.dk)

			assert.Equal(t, c.expectedOptional, optionalScopes)
			assert.Equal(t, c.shouldError, err != nil)
		})
	}
}

func TestTokens_VerifyValues(t *testing.T) {
	validTokens := Tokens{
		APIKey: new(newToken(APIKey, "valid-value")),
	}
	invalidTokens := Tokens{
		APIKey: new(newToken(APIKey, " invalid-value ")),
	}

	require.NoError(t, validTokens.VerifyValues())
	require.EqualError(t, invalidTokens.VerifyValues(), "token 'apiToken' contains leading or trailing whitespaces")
}

func TestCheckForDataIngestToken(t *testing.T) {
	t.Run("data ingest token is present, but empty", func(t *testing.T) {
		tokens := Tokens{
			DataIngestKey: &Token{},
		}

		assert.False(t, CheckForDataIngestToken(tokens))
	})

	t.Run("data ingest token is present and not empty", func(t *testing.T) {
		tokens := Tokens{
			DataIngestKey: &Token{
				Value: "token",
			},
		}

		assert.True(t, CheckForDataIngestToken(tokens))
	})

	t.Run("data ingest token is not present", func(t *testing.T) {
		tokens := Tokens{}

		assert.False(t, CheckForDataIngestToken(tokens))
	})
}

func TestTokens_HasPlatformToken(t *testing.T) {
	tests := []struct {
		name     string
		tokens   Tokens
		expected bool
	}{
		{
			name:     "no api token",
			tokens:   Tokens{},
			expected: false,
		},
		{
			name:     "empty api token value",
			tokens:   Tokens{APIKey: &Token{Value: ""}},
			expected: false,
		},
		{
			name:     "regular api token",
			tokens:   Tokens{APIKey: &Token{Value: "dt0c01.regular-token"}},
			expected: false,
		},
		{
			name:     "platform api token",
			tokens:   Tokens{APIKey: &Token{Value: dttoken.PlatformPrefix + ".platform-token"}},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.tokens.HasPlatformToken())
		})
	}
}

func TestGetMissingScopes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want []string
	}{
		{
			name: "nil error returns nil",
			err:  nil,
			want: nil,
		},
		{
			name: "single ScopeError returns its missing scopes",
			err: ScopeError{
				Token:         APIKey,
				MissingScopes: []string{"DataExport", "InstallerDownload"},
			},
			want: []string{"DataExport", "InstallerDownload"},
		},
		{
			name: "single ScopeError with no missing scopes returns nil",
			err: ScopeError{
				Token:         APIKey,
				MissingScopes: nil,
			},
			want: nil,
		},
		{
			name: "non-ScopeError returns nil",
			err:  errors.New("some error"),
			want: nil,
		},
		{
			name: "missing scopes are only reported once, even across ScopeErrors",
			err: errors.Join(
				ScopeError{
					Token:         APIKey,
					MissingScopes: []string{"DataExport", "DataExport", "InstallerDownload"},
				},
				ScopeError{
					Token:         DataIngestKey,
					MissingScopes: []string{"InstallerDownload"},
				},
			),
			want: []string{"DataExport", "InstallerDownload"},
		},
		{
			name: "joined non-ScopeErrors returns nil",
			err: errors.Join(
				errors.New("some error"),
				errors.New("another error"),
			),
			want: nil,
		},
		{
			name: "joined mixed errors returns only ScopeError missing scopes",
			err: errors.Join(
				ScopeError{
					Token:         APIKey,
					MissingScopes: []string{"DataExport"},
				},
				errors.New("some non-scope error"),
			),
			want: []string{"DataExport"},
		},
	}

	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, GetMissingScopes(c.err))
		})
	}
}
