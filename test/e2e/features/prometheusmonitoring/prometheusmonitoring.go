// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

//go:build e2e

package prometheusmonitoring

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/status"
	pmapi "github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8sdeployment"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/objects/k8sstatefulset"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/features/consts"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/components/dynakube"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/components/operator"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/kubernetes/manifests"
	k8sobject "github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/kubernetes/objects"
	e2edeployment "github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/kubernetes/objects/k8sdeployment"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/logs"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/registry"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/tenant"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/project"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/e2e-framework/klient/decoder"
	"sigs.k8s.io/e2e-framework/pkg/envconf"
	"sigs.k8s.io/e2e-framework/pkg/features"
)

const (
	defaultTargetAllocatorRepo       = "public.ecr.aws/dynatrace/otel-target-allocator"
	targetAllocatorImageEnvVar       = "E2E_TARGET_ALLOCATOR_IMAGE"
	targetAllocatorImageDigestEnvVar = "E2E_TARGET_ALLOCATOR_IMAGE_DIGEST"

	targetAllocatorContainerName = "targetallocator"
	deniedFSAccessLogMessage     = "dropping scrape config that references arbitrary file path"
)

var serviceMonitorFileRef = filepath.Join(project.TestDataDir(), "prometheusmonitoring/servicemonitor-file-ref.yaml")

// e2eResources overrides the (large) CRD defaults so the components fit on small e2e clusters.
func e2eResources() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("50m"),
			corev1.ResourceMemory: resource.MustParse("100Mi"),
		},
	}
}

func Feature(t *testing.T) features.Feature {
	builder := features.New("lifecycle")

	// skipping if deployed via manifests due to --set prometheus.installCRDs=true
	// which can break if ran againsts OCP, as OCP has those CRDs builtin
	if os.Getenv("MANIFESTS") == "true" {
		t.Skip("Skipping Prometheus tests with manifests installation, helm options are not supported")
	}

	secretConfig := tenant.GetSingleTenantSecret(t)

	dk := dynakube.New(
		dynakube.WithAPIURL(secretConfig.APIURL),
		dynakube.WithSelfMonitoringImage(dynakube.GetLatestOTelCollectorImageTagURI(t)),
	)

	pm := &pmapi.PrometheusMonitoring{
		Name:      "monitoring",
		Namespace: operator.DefaultNamespace,
		Spec: pmapi.PrometheusMonitoringSpec{
			DynaKubeName: dk.Name,
			TargetAllocator: pmapi.TargetAllocatorSpec{
				Image:     registry.GetLatestImageTagURI(t, defaultTargetAllocatorRepo, targetAllocatorImageEnvVar),
				Resources: e2eResources(),
			},
			Scraper: pmapi.ScraperSpec{
				Image:     dynakube.GetLatestOTelCollectorImageTagURI(t),
				Resources: e2eResources(),
			},
			Gateway: pmapi.GatewaySpec{
				Image:     dynakube.GetLatestOTelCollectorImageTagURI(t),
				Resources: e2eResources(),
			},
		},
	}

	dynakube.Install(builder, secretConfig, dk)

	builder.Assess("created PrometheusMonitoring", k8sobject.Create(pm))
	builder.Assess("PrometheusMonitoring becomes ready", waitForPhase(pm, status.Running))
	builder.Assess("gateway is ready", k8sobject.Eventually(pm.Gateway().GetStatefulSetName(), pm.Namespace, k8sstatefulset.IsRolloutComplete))
	builder.Assess("scraper is ready", k8sobject.Eventually(pm.Scraper().GetDeploymentName(), pm.Namespace, k8sdeployment.IsRolloutComplete))
	builder.Assess("target allocator is ready", k8sobject.Eventually(pm.TargetAllocator().GetDeploymentName(), pm.Namespace, k8sdeployment.IsRolloutComplete))

	builder.Assess("self-monitoring collector is ready", k8sobject.Eventually(dk.SelfMonitoringName(), dk.Namespace, k8sdeployment.IsRolloutComplete))

	assessMTLS(builder, pm)

	builder.Assess("target allocator denies file system access by default", k8sobject.Expect(pm.Name, pm.Namespace, func(pm *pmapi.PrometheusMonitoring) bool {
		return pm.Spec.TargetAllocator.IsFSAccessDenied() && pm.Spec.TargetAllocator.DenyFSAccessThroughSMs != nil
	}))
	builder.Assess("created ServiceMonitor referencing a file", helpers.ToFeatureFunc(manifests.InstallFromFile(serviceMonitorFileRef, decoder.MutateNamespace(pm.Namespace)), true))
	builder.Assess("target allocator denies the file reference", targetAllocatorLogsContain(pm, deniedFSAccessLogMessage))
	builder.Assess("deleted ServiceMonitor", helpers.ToFeatureFunc(manifests.UninstallFromFile(serviceMonitorFileRef, decoder.MutateNamespace(pm.Namespace)), true))

	var previousTargetAllocatorImage, previousScraperImage, previousGatewayImage string

	builder.Assess("updated PrometheusMonitoring", k8sobject.Update(pm.Name, pm.Namespace, func(t *testing.T, pm *pmapi.PrometheusMonitoring) {
		previousTargetAllocatorImage = pm.Status.TargetAllocator.ResolvedImage
		previousScraperImage = pm.Status.Scraper.ResolvedImage
		previousGatewayImage = pm.Status.Gateway.ResolvedImage

		pm.Spec.TargetAllocator.Image = registry.GetLatestImageDigestURI(t, defaultTargetAllocatorRepo, targetAllocatorImageDigestEnvVar)
		pm.Spec.Scraper.Image = dynakube.GetLatestOTelCollectorImageDigestURI(t)
		pm.Spec.Gateway.Image = dynakube.GetLatestOTelCollectorImageDigestURI(t)
	}))
	builder.Assess("PrometheusMonitoring is deploying", waitForPhase(pm, status.Deploying))
	builder.Assess("PrometheusMonitoring becomes ready after update", waitForPhase(pm, status.Running))
	builder.Assess("gateway is ready after update", k8sobject.Eventually(pm.Gateway().GetStatefulSetName(), pm.Namespace, k8sstatefulset.IsRolloutComplete))
	builder.Assess("scraper is ready after update", k8sobject.Eventually(pm.Scraper().GetDeploymentName(), pm.Namespace, k8sdeployment.IsRolloutComplete))
	builder.Assess("target allocator is ready after update", k8sobject.Eventually(pm.TargetAllocator().GetDeploymentName(), pm.Namespace, k8sdeployment.IsRolloutComplete))

	builder.Assess("resolved images changed", k8sobject.Expect(pm.Name, pm.Namespace, func(pm *pmapi.PrometheusMonitoring) bool {
		return pm.Status.TargetAllocator.ResolvedImage != previousTargetAllocatorImage &&
			pm.Status.Scraper.ResolvedImage != previousScraperImage &&
			pm.Status.Gateway.ResolvedImage != previousGatewayImage
	}))

	builder.Assess("deleted PrometheusMonitoring", k8sobject.Delete(pm))
	builder.Assess("gateway deleted", k8sobject.WaitForDeletion(gatewayStatefulSet(pm)))
	builder.Assess("scraper deleted", k8sobject.WaitForDeletion(scraperDeployment(pm)))
	builder.Assess("target allocator deleted", k8sobject.WaitForDeletion(targetAllocatorDeployment(pm)))

	// Ensure the object gets cleaned up even if a previous step failed
	builder.Teardown(k8sobject.Delete(pm))

	return builder.Feature()
}

func PublicRegistry(t *testing.T) features.Feature {
	builder := features.New("public-registry")

	// skipping if deployed via manifests due to --set prometheus.installCRDs=true
	// which can break if ran againsts OCP, as OCP has those CRDs builtin
	if os.Getenv("MANIFESTS") == "true" {
		t.Skip("Skipping Prometheus tests with manifests installation, helm options are not supported")
	}
	builder.Assess("devregistry pull secret exists", k8sobject.Expect(consts.DevRegistryPullSecretName, operator.DefaultNamespace, k8sobject.SecretExists))

	secretConfig := tenant.GetSingleTenantSecret(t)

	dk := dynakube.New(
		dynakube.WithAPIURL(secretConfig.APIURL),
		dynakube.WithSelfMonitoring(),
		dynakube.WithCustomPullSecret(consts.DevRegistryPullSecretName),
	)

	pm := &pmapi.PrometheusMonitoring{
		Name:      "monitoring",
		Namespace: operator.DefaultNamespace,
		Spec: pmapi.PrometheusMonitoringSpec{
			DynaKubeName:    dk.Name,
			TargetAllocator: pmapi.TargetAllocatorSpec{Resources: e2eResources()},
			Scraper:         pmapi.ScraperSpec{Resources: e2eResources()},
			Gateway:         pmapi.GatewaySpec{Resources: e2eResources()},
		},
	}

	dynakube.Install(builder, secretConfig, dk)

	builder.Assess("created PrometheusMonitoring", k8sobject.Create(pm))
	builder.Assess("PrometheusMonitoring becomes ready", waitForPhase(pm, status.Running))
	builder.Assess("gateway is ready", k8sobject.Eventually(pm.Gateway().GetStatefulSetName(), pm.Namespace, k8sstatefulset.IsRolloutComplete))
	builder.Assess("scraper is ready", k8sobject.Eventually(pm.Scraper().GetDeploymentName(), pm.Namespace, k8sdeployment.IsRolloutComplete))
	builder.Assess("target allocator is ready", k8sobject.Eventually(pm.TargetAllocator().GetDeploymentName(), pm.Namespace, k8sdeployment.IsRolloutComplete))

	builder.Assess("self-monitoring collector is ready", k8sobject.Eventually(dk.SelfMonitoringName(), dk.Namespace, k8sdeployment.IsRolloutComplete))

	builder.Teardown(k8sobject.Delete(pm))

	return builder.Feature()
}

// targetAllocatorLogsContain waits until any target allocator pod has logged the expected message.
func targetAllocatorLogsContain(pm *pmapi.PrometheusMonitoring, message string) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		key := client.ObjectKey{Name: pm.TargetAllocator().GetDeploymentName(), Namespace: pm.Namespace}

		require.EventuallyWithT(t, func(c *assert.CollectT) {
			found := false

			err := e2edeployment.NewQuery(ctx, envConfig.Client().Resources(), key).ForEachPod(func(pod *corev1.Pod) {
				if strings.Contains(logs.ReadLog(ctx, t, envConfig, pod.Namespace, pod.Name, targetAllocatorContainerName), message) {
					found = true
				}
			})
			require.NoError(c, err)
			assert.True(c, found, "target allocator did not log %q", message)
		}, 2*time.Minute, 5*time.Second)

		return ctx
	}
}

func gatewayStatefulSet(pm *pmapi.PrometheusMonitoring) *appsv1.StatefulSet {
	return &appsv1.StatefulSet{Name: pm.Gateway().GetStatefulSetName(), Namespace: pm.Namespace}
}

func scraperDeployment(pm *pmapi.PrometheusMonitoring) *appsv1.Deployment {
	return &appsv1.Deployment{Name: pm.Scraper().GetDeploymentName(), Namespace: pm.Namespace}
}

func targetAllocatorDeployment(pm *pmapi.PrometheusMonitoring) *appsv1.Deployment {
	return &appsv1.Deployment{Name: pm.TargetAllocator().GetDeploymentName(), Namespace: pm.Namespace}
}

func waitForPhase(pm *pmapi.PrometheusMonitoring, expectedPhase status.DeploymentPhase) features.Func {
	return k8sobject.Eventually(pm.Name, pm.Namespace, func(pm *pmapi.PrometheusMonitoring) bool {
		return pm.Status.Phase == expectedPhase
	})
}
