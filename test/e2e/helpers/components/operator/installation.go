// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

//go:build e2e

package operator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/components/csi"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/components/webhook"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/kubernetes/objects/k8sdeployment"
	e2eplatform "github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/platform"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/project"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/e2e-framework/pkg/env"
	"sigs.k8s.io/e2e-framework/pkg/envconf"
	"sigs.k8s.io/e2e-framework/third_party/helm"
)

const (
	helmRegistryURL      = "oci://public.ecr.aws/dynatrace/dynatrace-operator"
	githubReleaseBaseURL = "https://github.com/Dynatrace/dynatrace-operator/releases/download"
)

// Install the operator chart with the specified tag and CSI mode.
func Install(releaseTag string, withCSI bool) env.Func {
	return func(ctx context.Context, envConfig *envconf.Config) (context.Context, error) {
		if releaseTag == "" {
			return ctx, errors.New("missing release tag")
		}
		err := InstallViaHelm(releaseTag, withCSI)
		if err != nil {
			return ctx, err
		}

		return VerifyInstall(ctx, envConfig, withCSI)
	}
}

// InstallLocal deploys the operator from filesystem — Helm, OLM, or manifests depending on env.
func InstallLocal(withCSI bool, extraOpts ...helm.Option) env.Func {
	return func(ctx context.Context, envConfig *envconf.Config) (context.Context, error) {
		switch {
		case os.Getenv("OLM") == "true":
			if withCSI {
				fmt.Println("skipping CSI tests with OLM installation") //nolint:forbidigo
				envConfig.WithSkipFeatureRegex(".*")

				return ctx, nil
			}

			warnExtraOptsIgnored("OLM", extraOpts)

			if err := installViaOLMLocalBundle(); err != nil {
				return ctx, err
			}
		case os.Getenv("MANIFESTS") == "true":
			warnExtraOptsIgnored("MANIFESTS", extraOpts)

			p, err := e2eplatform.NewResolver().GetPlatform()
			if err != nil {
				return ctx, err
			}

			if err := InstallViaManifests(p, withCSI); err != nil {
				return ctx, err
			}
		default:
			if err := InstallViaHelm("", withCSI, extraOpts...); err != nil {
				return ctx, err
			}
		}

		return VerifyInstall(ctx, envConfig, withCSI)
	}
}

func warnExtraOptsIgnored(method string, extraOpts []helm.Option) {
	if len(extraOpts) > 0 {
		fmt.Printf("%s=true: extraOpts are ignored\n", method) //nolint:forbidigo
	}
}

func installViaOLMLocalBundle() error {
	err := execMakeCommand(project.RootDir(), "bundle/show-image-ref")
	if err != nil {
		return err
	}

	return execMakeCommand(project.RootDir(), "bundle/run")
}

func Uninstall(withCSI bool) env.Func {
	return func(ctx context.Context, envConfig *envconf.Config) (context.Context, error) {
		rootDir := project.RootDir()

		switch {
		case os.Getenv("OLM") == "true":
			return ctx, execMakeCommand(rootDir, "bundle/cleanup")
		case os.Getenv("MANIFESTS") == "true":
			p, err := e2eplatform.NewResolver().GetPlatform()
			if err != nil {
				return ctx, err
			}

			return ctx, UninstallViaManifests(p, withCSI)
		default:
			if withCSI {
				ctx, err := csi.CleanUpEachPod(DefaultNamespace)(ctx, envConfig)
				if err != nil {
					return ctx, err
				}
			}

			return ctx, execMakeCommand(rootDir, "undeploy", fmt.Sprintf("ENABLE_CSI=%t", withCSI))
		}
	}
}

func VerifyInstall(ctx context.Context, envConfig *envconf.Config, withCSI bool) (context.Context, error) {
	ctx, err := WaitForDeployment(DefaultNamespace)(ctx, envConfig)
	if err != nil {
		return ctx, err
	}
	ctx, err = webhook.WaitForDeployment(DefaultNamespace)(ctx, envConfig)
	if err != nil {
		return ctx, err
	}

	if withCSI {
		ctx, err = csi.WaitForDaemonset(DefaultNamespace)(ctx, envConfig)
		if err != nil {
			return ctx, err
		}
	}

	ctx, err = PrintDeploymentMetadata(ctx, envConfig)
	if err != nil {
		return ctx, err
	}

	return ctx, nil
}

func PrintDeploymentMetadata(ctx context.Context, envConfig *envconf.Config) (context.Context, error) {
	resource := envConfig.Client().Resources()

	return ctx, k8sdeployment.NewQuery(ctx, resource, client.ObjectKey{
		Name:      DeploymentName,
		Namespace: DefaultNamespace,
	}).ForEachPod(func(pod *corev1.Pod) {
		fmt.Printf("Metadata for all containers for %s\n", DeploymentName) //nolint:forbidigo
		for _, container := range pod.Status.ContainerStatuses {
			fmt.Printf("\tcontainer name: %s\n", container.Name) //nolint:forbidigo
			fmt.Printf("\timage: %s\n", container.Image)         //nolint:forbidigo
			fmt.Printf("\timageID: %s\n", container.ImageID)     //nolint:forbidigo
		}
	})
}

func execMakeCommand(rootDir, makeTarget string, envVariables ...string) error {
	command := exec.Command("make", "-C", rootDir, makeTarget)
	command.Env = os.Environ()
	command.Env = append(command.Env, envVariables...)
	b, bErr := new(bytes.Buffer), new(bytes.Buffer)
	command.Stdout = b
	command.Stderr = bErr
	err := command.Run()

	if len(b.String()) != 0 {
		fmt.Println("out:", b.String()) //nolint:forbidigo
	}

	if len(bErr.String()) != 0 {
		fmt.Println("err:", bErr.String()) //nolint:forbidigo
	}

	return err
}

func InstallViaHelm(releaseTag string, withCSI bool, extraOpts ...helm.Option) error {
	manager := helm.New("''")

	p, err := e2eplatform.NewResolver().GetPlatform()
	if err != nil {
		return err
	}

	opts, err := getHelmOptions(releaseTag, p, withCSI)
	if err != nil {
		return err
	}

	var klogLevel klog.Level
	// Show helm command args and output
	// Set only fails if the input does not conform to stronv.ParseInt(x, 10, 32)
	_ = klogLevel.Set("4")
	defer func() {
		// Reset to default value to prevent other logs from showing up
		_ = klogLevel.Set("0")
	}()

	return manager.RunUpgrade(append(opts, extraOpts...)...)
}

func UninstallViaHelm(releaseName, namespace string, extraOpts ...helm.Option) error {
	return helm.New("''").RunUninstall(append([]helm.Option{
		helm.WithReleaseName(releaseName),
		helm.WithNamespace(namespace),
	}, extraOpts...)...)
}

// InstallViaManifests applies the pre-generated operator manifests for the given platform
func InstallViaManifests(platform string, withCSI bool) error {
	cmd := "manifests/apply/" + platform

	if withCSI {
		cmd += "/csi"
	}

	return execMakeCommand(
		project.RootDir(),
		cmd,
	)
}

// UninstallViaManifests deletes the operator manifests for the given platform
func UninstallViaManifests(platform string, withCSI bool) error {
	cmd := "manifests/delete/" + platform

	if withCSI {
		cmd += "/csi"
	}

	return execMakeCommand(
		project.RootDir(),
		cmd,
	)
}

// InstallReleasedManifest downloads and applies operator manifests from a GitHub release.
func InstallReleasedManifest(releaseTag string, withCSI bool) env.Func {
	return func(ctx context.Context, envConfig *envconf.Config) (context.Context, error) {
		p, err := e2eplatform.NewResolver().GetPlatform()
		if err != nil {
			return ctx, err
		}

		filename := p + ".yaml"
		if withCSI {
			filename = p + "-csi.yaml"
		}

		manifestURL := fmt.Sprintf("%s/v%s/%s", githubReleaseBaseURL, releaseTag, filename)
		if err = execMakeCommand(project.RootDir(), "manifests/apply/released", "MANIFEST_URL="+manifestURL); err != nil {
			return ctx, err
		}

		return VerifyInstall(ctx, envConfig, withCSI)
	}
}

func getHelmOptions(releaseTag, platform string, withCSI bool) ([]helm.Option, error) {
	opts := []helm.Option{
		helm.WithReleaseName("dynatrace-operator"),
		helm.WithNamespace("dynatrace"),
		helm.WithArgs("--create-namespace"),
		helm.WithArgs("--install"),
		helm.WithArgs("--rollback-on-failure"),
		helm.WithArgs("--set", fmt.Sprintf("platform=%s", platform)),
		helm.WithArgs("--set", "installCRD=true"),
		helm.WithArgs("--set", fmt.Sprintf("csidriver.enabled=%t", withCSI)),
		helm.WithArgs("--set", "manifests=true"),
		helm.WithArgs("--set", "debugLogs=true"),
	}

	// Installs the monitoring.coreos.com CRDs, must not be used on OCP as it has them builtin.
	if os.Getenv("PROMETHEUS_CRDS") == "true" && platform != e2eplatform.OpenshiftEnvValue {
		opts = append(opts, helm.WithArgs("--set", "prometheus.installCRDs=true"))
	}

	isFIPS := os.Getenv("FIPS") == "true"

	// Install from registry
	if releaseTag != "" {
		if isFIPS {
			opts = append(
				opts,
				helm.WithArgs("--set", "imageRef.repository="+strings.TrimPrefix(helmRegistryURL, "oci://")),
				helm.WithArgs("--set", "imageRef.tag=v"+releaseTag+"-fips"),
			)
		}

		return append(
			opts,
			helm.WithArgs(helmRegistryURL),
			helm.WithVersion(releaseTag),
		), nil
	}

	rootDir := project.RootDir()
	imageRef, err := getImageRef(rootDir, isFIPS)
	if err != nil {
		return nil, err
	}

	if imageRef == "" {
		return nil, errors.New("could not determine operator image")
	}

	// if target branch is set and not main, it means that we are running tests on a feature branch, so we want to
	// install the operator using local helm chart and target branch
	if targetBranch, ok := os.LookupEnv("TARGET_BRANCH"); ok && targetBranch != "main" {
		return append(
			opts,
			helm.WithArgs("--set", "image="+strings.TrimSpace(imageRef)),
			helm.WithArgs("--set", "imageRef.pullPolicy=Always"),
			helm.WithArgs(filepath.Join(rootDir, "config", "helm", "chart", "default")),
		), nil
	}

	// Install nightly
	if chartURI := os.Getenv("HELM_CHART"); strings.HasSuffix(chartURI, ":0.0.0-nightly-chart") {
		opts = append(opts, helm.WithArgs(chartURI))
		if isFIPS {
			repository := strings.TrimPrefix(strings.TrimSuffix(chartURI, ":0.0.0-nightly-chart"), "oci://")
			opts = append(
				opts,
				helm.WithArgs("--set", "imageRef.repository="+repository),
				helm.WithArgs("--set", "imageRef.tag=nightly-fips"),
				helm.WithArgs("--set", "imageRef.pullPolicy=Always"),
			)
		}

		return opts, nil
	}

	return append(
		opts,
		helm.WithArgs("--set", "image="+strings.TrimSpace(imageRef)),
		helm.WithArgs("--set", "imageRef.pullPolicy=Always"),
		helm.WithArgs(filepath.Join(rootDir, "config", "helm", "chart", "default")),
	), nil
}

// Cache image ref on first invocation to allow switching branches.
var imageRef string

func getImageRef(rootDir string, fips bool) (string, error) {
	if imageRef == "" {
		cmdShowImage := "deploy/show-image-ref"

		if fips {
			cmdShowImage = "deploy/show-image-ref/fips"
		}

		command := exec.Command("make", "-C", rootDir, cmdShowImage)
		command.Env = os.Environ()
		stdout, stderr := new(bytes.Buffer), new(bytes.Buffer)
		command.Stdout = stdout
		command.Stderr = stderr
		err := command.Run()
		if err != nil || stderr.String() != "" {
			return "", fmt.Errorf("%s: %w", stderr, err)
		}
		lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
		stdout.Reset()
		for _, line := range lines {
			// make prints things to stdout, e.g. make[1]: Entering directory
			if !strings.HasPrefix(line, "make") {
				stdout.WriteString(line)
			}
		}

		imageRef = stdout.String()
	}

	return imageRef, nil
}

// SkipOnManifests skips the test when the operator is installed via manifests (MANIFESTS=true).
func SkipOnManifests(t *testing.T) {
	t.Helper()

	if os.Getenv("MANIFESTS") == "true" {
		t.Skip("skipping test, not supported with manifest installation (MANIFESTS=true)")
	}
}

// SkipUnlessManifests skips the test when the operator is not installed via manifests (MANIFESTS=true).
func SkipUnlessManifests(t *testing.T) {
	t.Helper()

	if os.Getenv("MANIFESTS") != "true" {
		t.Skip("skipping manifest test, MANIFESTS=true is not set")
	}
}
