// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

//go:build e2e

package telemetryingest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/activegate"
	dynakubev1beta5 "github.com/Dynatrace/dynatrace-operator/pkg/api/v1beta5/dynakube"
	otelcconsts "github.com/Dynatrace/dynatrace-operator/pkg/controllers/dynakube/otelc/consts"
	"github.com/Dynatrace/dynatrace-operator/pkg/otelcfg"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/features/consts"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers"
	componentActiveGate "github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/components/activegate"
	componentDynakube "github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/components/dynakube"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/components/operator"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/curl"
	k8sobject "github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/kubernetes/objects"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/kubernetes/objects/k8spod"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/kubernetes/objects/k8ssecret"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/kubernetes/objects/k8sstatefulset"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/logs"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/tenant"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/tls"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	apimachinerywait "k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/e2e-framework/klient/wait"
	"sigs.k8s.io/e2e-framework/klient/wait/conditions"
	"sigs.k8s.io/e2e-framework/pkg/envconf"
	"sigs.k8s.io/e2e-framework/pkg/features"
)

const (
	TelemetryIngestTLSCrt = "custom-cas/tls-telemetry-ingest.crt"
	TelemetryIngestTLSKey = "custom-cas/tls-telemetry-ingest.key"

	collectorContainerName = "collector"
	otlpIngestPodName      = "otlp-ingest"

	// collectorReadyMessage is logged by the collector once all pipelines are built and running.
	collectorReadyMessage = "Everything is ready. Begin running and processing data."
	collectorStartTimeout = 2 * time.Minute

	// exportWindow covers the batch processor timeout (60s), so the OTLP data is flushed to the ActiveGate within it.
	exportWindow = 90 * time.Second

	// otlpTracesPayload is a minimal OTLP/HTTP JSON traces request with one span.
	// Traces are used instead of logs, because the e2e tenants have no log license.
	otlpTracesPayload = `{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"e2e-release-telemetryingest"}}]},"scopeSpans":[{"spans":[{"traceId":"5b8efff798038103d269b633813fc60c","spanId":"eee19b7ec3c1b174","name":"e2e release telemetryIngest","kind":1,"startTimeUnixNano":"1700000000000000000","endTimeUnixNano":"1700000001000000000"}]}]}]}`
)

// Rollout of OTel collector when no ActiveGate is configured in the Dynakube
func WithPublicActiveGate(t *testing.T) features.Feature {
	builder := features.New("telemetryingest-with-public-ag-components-rollout")

	secretConfig := tenant.GetSingleTenantSecret(t)

	options := []componentDynakube.Option{
		componentDynakube.WithAPIURL(secretConfig.APIURL),
		componentDynakube.WithTelemetryIngestEnabled(true),
		componentDynakube.WithOTelCollectorImageRef(t, componentDynakube.GetLatestOTelCollectorImageTagURI(t)),
	}

	testDynakube := componentDynakube.New(options...)

	componentDynakube.Install(builder, secretConfig, testDynakube)

	builder.Assess("otel collector started", k8sstatefulset.IsReady(testDynakube.OTelCollectorStatefulsetName(), testDynakube.Namespace))
	builder.Assess("otel collector config created", checkOTelCollectorConfig(testDynakube))
	builder.Assess("otel collector service created", checkOTelCollectorService(testDynakube))

	return builder.Feature()
}

// Fresh install of a released operator with telemetryIngest enabled and the latest OTel collector image from the public registry.
func WithReleasedOperator(t *testing.T, releaseTag string) features.Feature {
	builder := features.New("telemetryingest-with-released-operator-" + releaseTag)

	builder.Assess("install operator "+releaseTag, helpers.ToFeatureFunc(operator.Install(releaseTag, false), true))

	secretConfig := tenant.GetSingleTenantSecret(t)

	collectorImage := componentDynakube.GetLatestOTelCollectorImageTagURI(t)
	t.Logf("operator %s, otel-collector image %s", releaseTag, collectorImage)

	options := []componentDynakube.Option{
		componentDynakube.WithName("telemetryingest-" + strings.ReplaceAll(releaseTag, ".", "-")),
		componentDynakube.WithAPIURL(secretConfig.APIURL),
		// All protocols supported since 1.6, listed explicitly so newer protocols don't break older releases.
		componentDynakube.WithTelemetryIngestEnabled(true, otelcfg.OTLPProtocol, otelcfg.JaegerProtocol, otelcfg.StatsdProtocol, otelcfg.ZipkinProtocol),
		componentDynakube.WithOTelCollectorImageRef(t, collectorImage),
	}

	testDynakube := componentDynakube.New(options...)

	// v1beta5 is served by all operator releases since 1.6
	previousVersionDynakube := &dynakubev1beta5.DynaKube{}
	require.NoError(t, previousVersionDynakube.ConvertFrom(testDynakube))
	componentDynakube.InstallPreviousVersion(builder, helpers.LevelAssess, secretConfig, previousVersionDynakube)

	// Operator < 1.10 reports the DynaKube Running before the collector is ready, so wait for it.
	// TODO: use k8sstatefulset.IsReady once operator releases < 1.10 are no longer tested.
	builder.Assess("otel collector started", k8sstatefulset.WaitFor(testDynakube.OTelCollectorStatefulsetName(), testDynakube.Namespace))
	builder.Assess("otel collector config created", checkOTelCollectorConfig(testDynakube))
	builder.Assess("otel collector service created", checkOTelCollectorService(testDynakube))

	assessOTLPIngest(builder, testDynakube)

	componentDynakube.CleanupPreviousVersion(builder, previousVersionDynakube)
	builder.WithTeardown("uninstall operator", helpers.SkipOnFailFast(helpers.ToFeatureFunc(operator.Uninstall(false), false)))

	return builder.Feature()
}

// Rollout of OTel collector and a local in-cluster ActiveGate. Make sure that components are cleaned up after telemetryIngest gets disabled.
func WithLocalActiveGateAndCleanup(t *testing.T) features.Feature {
	builder := features.New("telemetryingest-with-local-active-gate-component-rollout-and-cleanup-after-disable")

	secretConfig := tenant.GetSingleTenantSecret(t)

	optionsTelemetryIngestEnabled := []componentDynakube.Option{
		componentDynakube.WithAPIURL(secretConfig.APIURL),
		componentDynakube.WithTelemetryIngestEnabled(true, "zipkin"),
		componentDynakube.WithOTelCollectorImageRef(t, componentDynakube.GetLatestOTelCollectorImageTagURI(t)),
		componentDynakube.WithActiveGateModules(activegate.KubeMonCapability.DisplayName),
		componentDynakube.WithActiveGateTLSSecret(consts.AgSecretName),
	}

	testDynakube := componentDynakube.New(optionsTelemetryIngestEnabled...)

	agSecret, err := createAgTLSSecret(testDynakube.Namespace)
	require.NoError(t, err, "failed to create ag-tls secret")
	builder.Assess("create AG TLS secret", k8ssecret.Create(agSecret))

	componentDynakube.Install(builder, secretConfig, testDynakube)
	builder.Assess("active gate pod is running", checkActiveGateContainer(testDynakube))

	builder.Assess("otel collector started", k8sstatefulset.IsReady(testDynakube.OTelCollectorStatefulsetName(), testDynakube.Namespace))
	builder.Assess("otel collector config created", checkOTelCollectorConfig(testDynakube))
	builder.Assess("otel collector service created", checkOTelCollectorService(testDynakube))
	builder.Assess("otel collector endpoint configmap created", checkOTelCollectorEndpointConfigMap(testDynakube))

	optionsTelemetryIngestDisabled := []componentDynakube.Option{
		componentDynakube.WithAPIURL(secretConfig.APIURL),
		componentDynakube.WithTelemetryIngestEnabled(false),
		componentDynakube.WithOTelCollectorImageRef(t, componentDynakube.GetLatestOTelCollectorImageTagURI(t)),
		componentDynakube.WithActiveGateModules(activegate.KubeMonCapability.DisplayName),
		componentDynakube.WithActiveGateTLSSecret(consts.AgSecretName),
	}

	testDynakubeNoTelemetryIngest := componentDynakube.New(optionsTelemetryIngestDisabled...)
	componentDynakube.Update(builder, testDynakubeNoTelemetryIngest)

	builder.Assess("otel collector shutdown", waitForShutdown(testDynakubeNoTelemetryIngest.OTelCollectorStatefulsetName(), testDynakubeNoTelemetryIngest.Namespace))
	builder.Assess("otel collector config removed", checkOTelCollectorConfigRemoved(testDynakubeNoTelemetryIngest))
	builder.Assess("otel collector service removed", checkOTelCollectorServiceRemoved(testDynakubeNoTelemetryIngest))
	builder.Assess("otel collector endpoint configmap removed", checkOTelCollectorEndpointConfigMapRemoved(testDynakubeNoTelemetryIngest))

	return builder.Feature()
}

// Rollout of OTel collector with TLS secret to secure the telemetryIngest endpoints
func WithTelemetryIngestEndpointTLS(t *testing.T) features.Feature {
	builder := features.New("telemetryingest-with-otel-collector-endpoint-tls")

	secretConfig := tenant.GetSingleTenantSecret(t)

	options := []componentDynakube.Option{
		componentDynakube.WithAPIURL(secretConfig.APIURL),
		componentDynakube.WithTelemetryIngestEnabled(true),
		componentDynakube.WithOTelCollectorImageRef(t, componentDynakube.GetLatestOTelCollectorImageTagURI(t)),
		componentDynakube.WithTelemetryIngestEndpointTLS(consts.TelemetryIngestTLSSecretName),
	}

	testDynakube := componentDynakube.New(options...)

	tlsSecret, err := tls.CreateTestdataTLSSecret(testDynakube.Namespace, consts.TelemetryIngestTLSSecretName, TelemetryIngestTLSKey, TelemetryIngestTLSCrt)
	require.NoError(t, err, "failed to create TLS secret for otel collector endpoints")

	builder.Assess("create OTel collector endpoint TLS secret", k8ssecret.Create(tlsSecret))

	componentDynakube.Install(builder, secretConfig, testDynakube)

	builder.Assess("otel collector started", k8sstatefulset.IsReady(testDynakube.OTelCollectorStatefulsetName(), testDynakube.Namespace))
	builder.Assess("otel collector config created", checkOTelCollectorConfig(testDynakube))
	builder.Assess("otel collector service created", checkOTelCollectorService(testDynakube))
	builder.Assess("otel collector endpoint configmap created", checkOTelCollectorEndpointConfigMap(testDynakube))

	builder.WithTeardown("deleted OTel collector endpoint TLS secret", k8ssecret.Delete(tlsSecret))

	return builder.Feature()
}

// Make sure the Otel collector configuration is updated and pods are restarted when protocols for telemetryIngest change
func OTelCollectorConfigUpdate(t *testing.T) features.Feature {
	builder := features.New("telemetryingest-configuration-update")

	secretConfig := tenant.GetSingleTenantSecret(t)

	optionsZipkin := []componentDynakube.Option{
		componentDynakube.WithAPIURL(secretConfig.APIURL),
		componentDynakube.WithTelemetryIngestEnabled(true, "zipkin"),
		componentDynakube.WithOTelCollectorImageRef(t, componentDynakube.GetLatestOTelCollectorImageTagURI(t)),
	}

	testDynakubeZipkin := componentDynakube.New(optionsZipkin...)

	componentDynakube.Install(builder, secretConfig, testDynakubeZipkin)

	builder.Assess("otel collector started", k8sstatefulset.IsReady(testDynakubeZipkin.OTelCollectorStatefulsetName(), testDynakubeZipkin.Namespace))
	builder.Assess("otel collector config created", checkOTelCollectorConfig(testDynakubeZipkin))
	builder.Assess("otel collector service created", checkOTelCollectorService(testDynakubeZipkin))
	builder.Assess("otel collector endpoint configmap created", checkOTelCollectorEndpointConfigMap(testDynakubeZipkin))

	var zipkinConfigResourceVersion string
	builder.Assess("otel collector zipkin configuration timestamp", getOTelCollectorConfigResourceVersion(testDynakubeZipkin, &zipkinConfigResourceVersion))

	var zipkinPodStartTS time.Time
	builder.Assess("otel collector zipkin pod creation timestamp", getOTelCollectorPodTimestamp(testDynakubeZipkin, &zipkinPodStartTS))

	optionsJaeger := []componentDynakube.Option{
		componentDynakube.WithAPIURL(secretConfig.APIURL),
		componentDynakube.WithTelemetryIngestEnabled(true, "jaeger"),
		componentDynakube.WithOTelCollectorImageRef(t, componentDynakube.GetLatestOTelCollectorImageTagURI(t)),
	}

	testDynakubeJaeger := componentDynakube.New(optionsJaeger...)
	componentDynakube.Update(builder, testDynakubeJaeger)

	builder.Assess("otel collector updated", k8sstatefulset.WaitFor(testDynakubeJaeger.OTelCollectorStatefulsetName(), testDynakubeJaeger.Namespace))
	builder.Assess("otel collector config updated", checkOTelCollectorConfig(testDynakubeJaeger))
	builder.Assess("otel collector service updated", checkOTelCollectorService(testDynakubeJaeger))

	var jaegerConfigResourceVersion string
	builder.Assess("otel collector jaeger configuration timestamp", getOTelCollectorConfigResourceVersion(testDynakubeJaeger, &jaegerConfigResourceVersion))
	builder.Assess("otel collector jaeger configuration updated", func(ctx context.Context, t *testing.T, config *envconf.Config) context.Context {
		assert.NotEqual(t, jaegerConfigResourceVersion, zipkinConfigResourceVersion)

		return ctx
	})

	var jaegerPodStartTS time.Time
	builder.Assess("otel collector jaeger pod creation timestamp", getOTelCollectorPodTimestamp(testDynakubeJaeger, &jaegerPodStartTS))
	builder.Assess("otel collector jaeger pod restarted", func(ctx context.Context, t *testing.T, config *envconf.Config) context.Context {
		assert.Greater(t, jaegerPodStartTS, zipkinPodStartTS)

		return ctx
	})

	return builder.Feature()
}

func checkActiveGateContainer(dk *dynakube.DynaKube) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		componentActiveGate.CheckContainer(dk)(ctx, t, envConfig)

		assertTelemetryIngestActiveGateModulesAreActive(ctx, t, envConfig, dk)

		return ctx
	}
}

func assertTelemetryIngestActiveGateModulesAreActive(ctx context.Context, t *testing.T, envConfig *envconf.Config, dk *dynakube.DynaKube) {
	var expectedModules = []string{"log_analytics_collector", "otlp_ingest"}
	var expectedServices = []string{"generic_ingest"}

	log := componentActiveGate.ReadActiveGateLog(ctx, t, envConfig, dk)

	/* componentActiveGate 2025-03-24 15:08:02 UTC INFO    [<exq67461>] [<collector.services>, ServicesManager] Services active: [generic_filecache, local_support_archive, generic_ingest] */
	servicesLog := logs.FindLineContainingText(log, "Services active:")
	for _, service := range expectedServices {
		assert.Contains(t, servicesLog, service, "ActiveGate services is not active: '"+service+"'")
	}

	head := strings.SplitAfter(log, "[<collector.modules>, ModulesManager] Modules:")
	require.Len(t, head, 2, "list of AG active modules not found")

	tail := strings.SplitAfter(head[1], "Lifecycle listeners:")
	require.NotEmpty(t, tail, "list of AG active modules not found")

	/*
		Expected log messages of the Gateway process:
			`Active:
				    log_analytics_collector"
				    generic_ingest"
				    otlp_ingest"
			Lifecycle listeners:`

		Warning: modules are printed in random order.
	*/
	for _, module := range expectedModules {
		assert.Contains(t, tail[0], module, "ActiveGate module is not active: '"+module+"'")
	}
}

func checkOTelCollectorConfig(dk *dynakube.DynaKube) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		otelCollectorConfig, err := getOTelCollectorConfigMap(dk, ctx, envConfig)
		require.NoError(t, err, "failed to get otel collector config")

		require.NotNil(t, otelCollectorConfig.Data)

		return ctx
	}
}

func checkOTelCollectorConfigRemoved(dk *dynakube.DynaKube) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		_, err := getOTelCollectorConfigMap(dk, ctx, envConfig)
		require.Error(t, err)
		assert.True(t, k8serrors.IsNotFound(err), "ConfigMap still exists")

		return ctx
	}
}

func getOTelCollectorConfigResourceVersion(dk *dynakube.DynaKube, resourceVersion *string) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		otelCollectorConfig, err := getOTelCollectorConfigMap(dk, ctx, envConfig)
		require.NoError(t, err, "failed to get otel collector config")

		*resourceVersion = otelCollectorConfig.ResourceVersion

		return ctx
	}
}

func checkOTelCollectorService(dk *dynakube.DynaKube) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		otelCollectorService, err := getOTelCollectorService(dk, ctx, envConfig)
		require.NoError(t, err)
		require.NotEmpty(t, otelCollectorService.Spec.Ports)

		return ctx
	}
}

// assessOTLPIngest sends an OTLP trace to the collector and checks that the collector exports it without errors.
func assessOTLPIngest(builder *features.FeatureBuilder, dk *dynakube.DynaKube) {
	url := fmt.Sprintf("http://%s.%s:%d/v1/traces", dk.TelemetryIngest().GetServiceName(), dk.Namespace, otelcfg.OTLPReceiverHTTPPort)
	// Collectors of operator < 1.10 have no readiness probe, so the receiver may not listen yet when the pod is Ready.
	// TODO: drop the curl retries once operator releases < 1.10 are no longer tested.
	pod := curl.NewPod(otlpIngestPodName, dk.Namespace, url,
		curl.WithArgs([]string{url, "--fail", "--verbose", "--max-time", "10",
			"--retry", "12", "--retry-delay", "5", "--retry-connrefused",
			"-H", "Content-Type: application/json", "--data", otlpTracesPayload}),
		curl.WithRestartPolicy(corev1.RestartPolicyNever),
	)

	builder.Assess("otel collector running without config errors", checkOTelCollectorRunning(dk))
	builder.Assess("send OTLP trace to the collector", k8sobject.Create(pod))
	builder.Assess("collector accepted OTLP trace", k8sobject.Eventually(pod.Name, pod.Namespace, func(p *corev1.Pod) bool {
		return p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed
	}))
	builder.Assess("OTLP request succeeded", k8sobject.Expect(pod.Name, pod.Namespace, func(p *corev1.Pod) bool {
		return p.Status.Phase == corev1.PodSucceeded
	}))
	builder.Assess("collector exported without errors", checkOTelCollectorExport(dk))
	builder.WithTeardown("delete OTLP ingest pod", k8sobject.Delete(pod))
}

func otelCollectorPodName(dk *dynakube.DynaKube) string {
	return dk.OTelCollectorStatefulsetName() + "-0"
}

// checkOTelCollectorRunning waits until the collector reports its pipelines as running and fails early on config errors.
func checkOTelCollectorRunning(dk *dynakube.DynaKube) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		podName := otelCollectorPodName(dk)

		err := wait.For(func(context.Context) (bool, error) {
			log := logs.ReadLog(ctx, t, envConfig, dk.Namespace, podName, collectorContainerName)

			for _, failure := range []string{"error decoding", "failed to build pipelines"} {
				if line := logs.FindLineContainingText(log, failure); line != "" {
					return false, fmt.Errorf("otel collector config error: %s", line)
				}
			}

			if logs.FindLineContainingText(log, collectorReadyMessage) != "" {
				return true, nil
			}

			t.Logf("otel collector %s is not running yet, retrying", podName)

			return false, nil
		}, wait.WithTimeout(collectorStartTimeout))
		require.NoError(t, err)

		return ctx
	}
}

// checkOTelCollectorExport watches the collector log for export errors while the batch is flushed to the ActiveGate.
// The collector doesn't log successful exports, so the check passes if no error shows up within the export window.
func checkOTelCollectorExport(dk *dynakube.DynaKube) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		podName := otelCollectorPodName(dk)

		err := wait.For(func(context.Context) (bool, error) {
			log := logs.ReadLog(ctx, t, envConfig, dk.Namespace, podName, collectorContainerName)

			if line := logs.FindLineContainingText(log, "Exporting failed"); line != "" {
				return false, fmt.Errorf("otel collector failed to export: %s", line)
			}

			return false, nil
		}, wait.WithTimeout(exportWindow), wait.WithInterval(5*time.Second))

		if apimachinerywait.Interrupted(err) {
			return ctx
		}
		require.NoError(t, err)

		return ctx
	}
}

func checkOTelCollectorEndpointConfigMap(dk *dynakube.DynaKube) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		cm, err := getOTelCollectorEndpointConfigMap(dk, ctx, envConfig)
		require.NoError(t, err)
		assert.NotNil(t, cm)

		return ctx
	}
}

func checkOTelCollectorServiceRemoved(dk *dynakube.DynaKube) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		_, err := getOTelCollectorService(dk, ctx, envConfig)
		require.Error(t, err)
		assert.True(t, k8serrors.IsNotFound(err), "Service still exists")

		return ctx
	}
}

func checkOTelCollectorEndpointConfigMapRemoved(dk *dynakube.DynaKube) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		_, err := getOTelCollectorEndpointConfigMap(dk, ctx, envConfig)
		require.Error(t, err)
		assert.True(t, k8serrors.IsNotFound(err), "Service still exists")

		return ctx
	}
}

func getOTelCollectorPodTimestamp(dk *dynakube.DynaKube, startTimestamp *time.Time) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		resources := envConfig.Client().Resources()

		podList := k8spod.ListForOwner(ctx, t, resources, dk.OTelCollectorStatefulsetName(), dk.Namespace)

		expectedPodCount := 1
		if dk.Spec.Templates.OpenTelemetryCollector.Replicas != nil && *dk.Spec.Templates.OpenTelemetryCollector.Replicas >= 1 {
			expectedPodCount = int(*dk.Spec.Templates.OpenTelemetryCollector.Replicas)
		}
		assert.Len(t, podList.Items, expectedPodCount)

		require.NotEmpty(t, podList.Items)
		*startTimestamp = podList.Items[0].Status.StartTime.Time

		return ctx
	}
}

func getOTelCollectorConfigMap(dk *dynakube.DynaKube, ctx context.Context, envConfig *envconf.Config) (*corev1.ConfigMap, error) {
	resources := envConfig.Client().Resources()

	var otelCollectorConfig corev1.ConfigMap
	err := resources.WithNamespace(dk.Namespace).Get(ctx, dk.Name+otelcconsts.TelemetryCollectorConfigmapSuffix, dk.Namespace, &otelCollectorConfig)

	if err != nil {
		return nil, err
	}

	return &otelCollectorConfig, nil
}

func getOTelCollectorService(dk *dynakube.DynaKube, ctx context.Context, envConfig *envconf.Config) (*corev1.Service, error) {
	resources := envConfig.Client().Resources()

	var otelCollectorService corev1.Service
	err := resources.WithNamespace(dk.Namespace).Get(ctx, dk.TelemetryIngest().GetServiceName(), dk.Namespace, &otelCollectorService)

	if err != nil {
		return nil, err
	}

	return &otelCollectorService, nil
}

func getOTelCollectorEndpointConfigMap(dk *dynakube.DynaKube, ctx context.Context, envConfig *envconf.Config) (*corev1.ConfigMap, error) {
	resources := envConfig.Client().Resources()

	var otelCollectorEndpointConfigMap corev1.ConfigMap
	err := resources.WithNamespace(dk.Namespace).Get(ctx, otelcconsts.OTLPAPIEndpointConfigMapName, dk.Namespace, &otelCollectorEndpointConfigMap)

	if err != nil {
		return nil, err
	}

	return &otelCollectorEndpointConfigMap, nil
}

func waitForShutdown(name string, namespace string) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		resources := envConfig.Client().Resources()

		err := wait.For(conditions.New(resources).ResourceDeleted(&appsv1.StatefulSet{
			Name:      name,
			Namespace: namespace,
		}), wait.WithTimeout(10*time.Minute))

		require.NoError(t, err)

		return ctx
	}
}

func createAgTLSSecret(namespace string) (*corev1.Secret, error) {
	agCrt, err := os.ReadFile(filepath.Join(project.TestDataDir(), consts.AgCertificate))
	if err != nil {
		return nil, err
	}

	agP12, err := os.ReadFile(filepath.Join(project.TestDataDir(), consts.AgCertificateAndPrivateKey))
	if err != nil {
		return nil, err
	}

	return k8ssecret.New(consts.AgSecretName, namespace,
		map[string][]byte{
			dynakube.TLSServerCrtDataName:          agCrt,
			consts.AgCertificateAndPrivateKeyField: agP12,
		}), nil
}
