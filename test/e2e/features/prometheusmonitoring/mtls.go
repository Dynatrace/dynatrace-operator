// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

//go:build e2e

package prometheusmonitoring

import (
	"fmt"
	"path/filepath"
	"slices"

	pmapi "github.com/Dynatrace/dynatrace-operator/pkg/api/v1alpha1/prometheusmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/controllers/tls"
	"github.com/Dynatrace/dynatrace-operator/pkg/otelcfg"
	"github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/curl"
	k8sobject "github.com/Dynatrace/dynatrace-operator/test/e2e/helpers/kubernetes/objects"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/e2e-framework/pkg/features"
)

const curlTLSDir = "/tls"

// assessMTLS calls the target allocator and the gateway with the scraper's client certificate, which must succeed,
// and without it, which must be rejected.
func assessMTLS(builder *features.FeatureBuilder, pm *pmapi.PrometheusMonitoring) {
	targets := []struct {
		name string
		url  string
		args []string
	}{
		// The scrape configs hold the resolved secrets.
		{"allocator", fmt.Sprintf("https://%s.%s/scrape_configs", pm.TargetAllocator().GetDeploymentName(), pm.Namespace), []string{"--fail"}},
		// gRPC answers curl's plain request with HTTP 415, so no --fail: only the handshake is checked.
		{"gateway", fmt.Sprintf("https://%s.%s:%d", pm.Gateway().GetStatefulSetName(), pm.Namespace, otelcfg.OTLPReceiverGRPCPort), nil},
	}

	clientCert := []string{"--cert", filepath.Join(curlTLSDir, corev1.TLSCertKey), "--key", filepath.Join(curlTLSDir, corev1.TLSPrivateKeyKey)}

	for _, target := range targets {
		args := slices.Concat([]string{target.url}, target.args)
		assessCurl(builder, pm, "mtls-"+target.name+"-without-cert", corev1.PodFailed, args)
		assessCurl(builder, pm, "mtls-"+target.name+"-with-cert", corev1.PodSucceeded, slices.Concat(args, clientCert))
	}
}

// assessCurl runs curl with args, the first of which is the URL, and expects the pod to end in the phase want.
func assessCurl(builder *features.FeatureBuilder, pm *pmapi.PrometheusMonitoring, name string, want corev1.PodPhase, args []string) {
	pod := curl.NewPod(name, pm.Namespace, args[0],
		curl.WithArgs(slices.Concat(args, []string{"--verbose", "--max-time", "10", "--cacert", filepath.Join(curlTLSDir, tls.CAKey)})),
		curl.WithRestartPolicy(corev1.RestartPolicyNever),
		withScraperCertificate(pm),
	)

	builder.Assess(name+": created curl pod", k8sobject.Create(pod))
	builder.Assess(name+": curl completed", k8sobject.Eventually(name, pm.Namespace, func(p *corev1.Pod) bool {
		return p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed
	}))
	builder.Assess(name+": curl "+string(want), k8sobject.Expect(name, pm.Namespace, func(p *corev1.Pod) bool {
		return p.Status.Phase == want
	}))
	builder.Teardown(k8sobject.Delete(pod))
}

// withScraperCertificate mounts the scraper's client certificate, and the CA to verify the servers.
func withScraperCertificate(pm *pmapi.PrometheusMonitoring) curl.Option {
	return func(pod *corev1.Pod) {
		pod.Spec.Volumes = append(pod.Spec.Volumes, corev1.Volume{
			Name:   "scraper-tls",
			Secret: &corev1.SecretVolumeSource{SecretName: pm.Scraper().GetTLSSecretName(), DefaultMode: new(int32(0o444))},
		})
		pod.Spec.Containers[0].VolumeMounts = append(pod.Spec.Containers[0].VolumeMounts, corev1.VolumeMount{
			Name: "scraper-tls", MountPath: curlTLSDir, ReadOnly: true,
		})
	}
}
