// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"context"
	"os"

	"github.com/Dynatrace/dynatrace-operator/cmd/webhook/certificates"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/defaulting"
	dynakubevalidation "github.com/Dynatrace/dynatrace-operator/pkg/api/validation/dynakube"
	edgeconnectvalidation "github.com/Dynatrace/dynatrace-operator/pkg/api/validation/edgeconnect"
	pmvalidation "github.com/Dynatrace/dynatrace-operator/pkg/api/validation/prometheusmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/logd"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/installconfig"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/fields/k8senv"
	"github.com/Dynatrace/dynatrace-operator/pkg/util/kubernetes/system"
	"github.com/Dynatrace/dynatrace-operator/pkg/version"
	"github.com/Dynatrace/dynatrace-operator/pkg/webhook"
	namespacemutator "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/namespace"
	podmutator "github.com/Dynatrace/dynatrace-operator/pkg/webhook/mutation/pod"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/discovery"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

const (
	use                        = "webhook-server"
	FlagCertificateDirectory   = "certs-dir"
	FlagCertificateFileName    = "cert"
	FlagCertificateKeyFileName = "cert-key"

	openshiftSecurityGVR = "security.openshift.io/v1"
)

var (
	certificateDirectory   string
	certificateFileName    string
	certificateKeyFileName string
)

func addFlags(cmd *cobra.Command) {
	cmd.PersistentFlags().StringVar(&certificateDirectory, FlagCertificateDirectory, "/tmp/webhook/certs", "Directory to look certificates for.")
	cmd.PersistentFlags().StringVar(&certificateFileName, FlagCertificateFileName, corev1.TLSCertKey, "File name for the public certificate.")
	cmd.PersistentFlags().StringVar(&certificateKeyFileName, FlagCertificateKeyFileName, corev1.TLSPrivateKeyKey, "File name for the private key.")
}

func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:          use,
		RunE:         run,
		SilenceUsage: true,
	}

	addFlags(cmd)

	return cmd
}

func run(cmd *cobra.Command, args []string) error {
	installconfig.ReadModules()
	version.LogVersion()
	logd.LogBaseLoggerSettings()

	namespace := os.Getenv(k8senv.PodNamespace)

	kubeConfig, err := config.GetConfig()
	if err != nil {
		return err
	}

	isOpenShift := false

	client, err := discovery.NewDiscoveryClientForConfig(kubeConfig)
	if err != nil {
		logd.Get().WithName("platform").Error(err, "failed to detect platform, due to discovery client issues")
	} else {
		_, err = client.ServerResourcesForGroupVersion(openshiftSecurityGVR)
		switch {
		case err == nil:
			logd.Get().WithName("platform").Info("detected platform", "platform", "openshift")

			isOpenShift = true
		case k8serrors.IsNotFound(err):
			logd.Get().WithName("platform").Info("detected platform", "platform", "kubernetes")
		default:
			logd.Get().WithName("platform").Error(err, "failed to detect platform, defaulting to kubernetes")
		}
	}

	webhookManager, err := createManager(kubeConfig, namespace, certificateDirectory, certificateFileName, certificateKeyFileName)
	if err != nil {
		return err
	}

	signalHandler := ctrl.SetupSignalHandler()

	err = startCertificateWatcher(cmd.Context(), webhookManager, namespace)
	if err != nil {
		return err
	}

	err = namespacemutator.AddWebhookToManager(webhookManager, namespace)
	if err != nil {
		return err
	}

	err = podmutator.AddWebhookToManager(signalHandler, webhookManager, namespace, isOpenShift)
	if err != nil {
		return err
	}

	err = dynakubevalidation.SetupWebhookWithManager(webhookManager)
	if err != nil {
		return err
	}

	clusterUID, err := system.GetUID(signalHandler, webhookManager.GetAPIReader())
	if err != nil {
		return err
	}

	err = defaulting.SetupWebhookWithManager(webhookManager, string(clusterUID))
	if err != nil {
		return err
	}

	err = edgeconnectvalidation.SetupWebhookWithManager(webhookManager)
	if err != nil {
		return err
	}

	err = pmvalidation.SetupWebhookWithManager(webhookManager)
	if err != nil {
		return err
	}

	err = webhookManager.Start(signalHandler)

	return errors.WithStack(err)
}

func startCertificateWatcher(ctx context.Context, webhookManager manager.Manager, namespace string) error {
	if !system.IsDeployedViaOLM() {
		watcher, err := certificates.NewCertificateWatcher(webhookManager, namespace, webhook.SecretCertsName)
		if err != nil {
			return err
		}

		watcher.WaitForCertificates(ctx)
	}

	return nil
}
