// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

//go:build e2e

package applicationmonitoring

import (
	"context"
	"testing"

	"github.com/Dynatrace/dynatrace-operator/pkg/api/exp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/consts"
	webhook "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod/mutator"
	dynakubeComponents "github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/components/dynakube"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/kubernetes/objects/k8ssecret"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/sample"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/tenant"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/e2e-framework/pkg/envconf"
	"sigs.k8s.io/e2e-framework/pkg/features"
)

// ApplicationMonitoring deployment without CSI driver
func WithoutCSI(t *testing.T) features.Feature {
	builder := features.New("app-monitoring-without-csi")
	secretConfig := tenant.GetSingleTenantSecret(t)

	options := []dynakubeComponents.Option{
		dynakubeComponents.WithAPIURL(secretConfig.APIURL),
		dynakubeComponents.WithApplicationMonitoringSpec(&oneagent.ApplicationMonitoringSpec{}),
		dynakubeComponents.WithAnnotations(map[string]string{
			exp.InjectionPullSecretReplicationKey: "true",
		}),
	}

	if !tenant.UsePlatformToken() {
		options = append(options, dynakubeComponents.WithUsePublicRegistryFF())
	}

	appOnlyDynakube := dynakubeComponents.New(options...)

	dynakubeComponents.Install(builder, secretConfig, appOnlyDynakube)

	sampleApp := sample.NewApp(t, appOnlyDynakube, sample.AsDeployment())
	builder.Assess("install sample app", sampleApp.Install())
	builder.Assess("check injection of additional pod", checkInjection(sampleApp))
	builder.Assess("check image pull secrets of additional pod", checkInjectedImagePullSecrets(sampleApp))
	builder.Assess("check existence of replicated image pull secret", k8ssecret.Exists(consts.BootstrapperPullSecretName, sampleApp.Namespace()))

	podSample := sample.NewApp(t, appOnlyDynakube,
		sample.WithName("only-pod-sample"),
	)
	builder.Assess("install additional pod", podSample.Install())
	builder.Assess("check injection of additional pod", checkInjection(podSample))
	builder.Assess("check image pull secrets of additional pod", checkInjectedImagePullSecrets(podSample))
	builder.Assess("check existence of replicated image pull secret", k8ssecret.Exists(consts.BootstrapperPullSecretName, podSample.Namespace()))

	randomUserSample := sample.NewApp(t, appOnlyDynakube,
		sample.WithName("random-user"),
		sample.AsDeployment(),
		sample.WithPodSecurityContext(corev1.PodSecurityContext{
			RunAsUser:  new(int64(1234)),
			RunAsGroup: new(int64(1234)),
		}),
	)
	builder.Assess("install sample app with random users set", randomUserSample.Install())
	builder.Assess("check injection of pods with random user", checkInjection(randomUserSample))
	builder.Assess("check image pull secrets of pods with random user", checkInjectedImagePullSecrets(randomUserSample))
	builder.Assess("check existence of replicated image pull secret", k8ssecret.Exists(consts.BootstrapperPullSecretName, randomUserSample.Namespace()))

	builder.Teardown(sampleApp.Uninstall())
	builder.Teardown(podSample.Uninstall())
	builder.Teardown(randomUserSample.Uninstall())

	return builder.Feature()
}

func checkInjection(deployment *sample.App) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		resource := envConfig.Client().Resources()
		samplePods := deployment.ListPods(ctx, t, resource)

		require.NotEmpty(t, samplePods.Items)

		for _, item := range samplePods.Items {
			require.NotNil(t, item.Spec.InitContainers)
			require.Equal(t, webhook.InstallContainerName, item.Spec.InitContainers[0].Name)
		}

		return ctx
	}
}

func checkInjectedImagePullSecrets(deployment *sample.App) features.Func {
	return func(ctx context.Context, t *testing.T, envConfig *envconf.Config) context.Context {
		resource := envConfig.Client().Resources()
		samplePods := deployment.ListPods(ctx, t, resource)

		require.NotEmpty(t, samplePods.Items)

		for _, item := range samplePods.Items {
			require.Contains(t, item.Spec.ImagePullSecrets, corev1.LocalObjectReference{Name: consts.BootstrapperPullSecretName})
		}

		return ctx
	}
}
