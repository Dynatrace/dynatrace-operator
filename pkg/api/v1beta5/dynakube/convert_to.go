// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

package dynakube

import (
	dynakubelatest "github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube"
	activegatelatest "github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/activegate"
	extensionslatest "github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/extensions"
	kspmlatest "github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/kspm"
	logmonitoringlatest "github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/logmonitoring"
	metadataenrichmentlatest "github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/metadataenrichment"
	oneagentlatest "github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/oneagent"
	telemetryingestlatest "github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/telemetryingest"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1beta5/dynakube/extensions"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1beta5/dynakube/kspm"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1beta5/dynakube/logmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/v1beta5/dynakube/oneagent"
	"sigs.k8s.io/controller-runtime/pkg/conversion"
)

// Convertto converts this version (src=v1beta5) to the Hub version.
func (src *DynaKube) ConvertTo(dstRaw conversion.Hub) error {
	dst := dstRaw.(*dynakubelatest.DynaKube)

	src.toStatus(dst)

	src.toBase(dst)
	src.toMetadataEnrichment(dst)
	src.toLogMonitoringSpec(dst)
	src.toKSPMSpec(dst)
	src.toOneAgentSpec(dst)
	src.toActiveGateSpec(dst)
	// we need to convert TelemetryIngestSpec first since `toTemplatesSpec` relies on it
	src.toTelemetryIngestSpec(dst)
	src.toTemplatesSpec(dst)

	return nil
}

func (src *DynaKube) toBase(dst *dynakubelatest.DynaKube) {
	// DeepCopy, so the annotation changes below don't leak into src (the maps would be shared otherwise)
	dst.ObjectMeta = *src.ObjectMeta.DeepCopy()
	if dst.Annotations == nil {
		// the removed fields are stored in the annotations
		dst.Annotations = map[string]string{}
	}

	// restore the fields that don't exist in this version from the annotations
	addedFields := dynakubelatest.NewAddedFields(dst.Annotations)
	dst.Spec.OperatorManagedNetworkZone = addedFields.OperatorManagedNetworkZone.Get()

	addedFields.Cleanup()

	dst.Spec.Proxy = src.Spec.Proxy
	dst.Spec.DynatraceAPIRequestThreshold = src.Spec.DynatraceAPIRequestThreshold
	dst.Spec.APIURL = src.Spec.APIURL
	dst.Spec.Tokens = src.Spec.Tokens
	dst.Spec.TrustedCAs = src.Spec.TrustedCAs
	dst.Spec.NetworkZone = src.Spec.NetworkZone
	dst.Spec.CustomPullSecret = src.Spec.CustomPullSecret
	dst.Spec.SkipCertCheck = src.Spec.SkipCertCheck
	dst.Spec.EnableIstio = src.Spec.EnableIstio
}

func (src *DynaKube) toLogMonitoringSpec(dst *dynakubelatest.DynaKube) {
	if src.Spec.LogMonitoring != nil {
		dst.Spec.LogMonitoring = &logmonitoringlatest.Spec{}
		dst.Spec.LogMonitoring.IngestRuleMatchers = make([]logmonitoringlatest.IngestRuleMatchers, 0)

		for _, rule := range src.Spec.LogMonitoring.IngestRuleMatchers {
			dst.Spec.LogMonitoring.IngestRuleMatchers = append(dst.Spec.LogMonitoring.IngestRuleMatchers, logmonitoringlatest.IngestRuleMatchers{
				Attribute: rule.Attribute,
				Values:    rule.Values,
			})
		}
	}
}

func (src *DynaKube) toKSPMSpec(dst *dynakubelatest.DynaKube) {
	if src.Spec.KSPM != nil {
		dst.Spec.KSPM = &kspmlatest.Spec{
			MappedHostPaths: src.Spec.KSPM.MappedHostPaths,
		}
	}
}

func (src *DynaKube) toOneAgentSpec(dst *dynakubelatest.DynaKube) { //nolint:dupl
	switch {
	case src.OneAgent().IsClassicFullStackMode():
		dst.Spec.OneAgent.ClassicFullStack = toHostInjectSpec(*src.Spec.OneAgent.ClassicFullStack)
		dynakubelatest.NewRemovedFields(dst.Annotations).AutoUpdate.Set(src.Spec.OneAgent.ClassicFullStack.AutoUpdate) //nolint:staticcheck
	case src.OneAgent().IsCloudNativeFullstackMode():
		dst.Spec.OneAgent.CloudNativeFullStack = &oneagentlatest.CloudNativeFullStackSpec{}
		dst.Spec.OneAgent.CloudNativeFullStack.HostInjectSpec = *toHostInjectSpec(src.Spec.OneAgent.CloudNativeFullStack.HostInjectSpec)
		dynakubelatest.NewRemovedFields(dst.Annotations).AutoUpdate.Set(src.Spec.OneAgent.CloudNativeFullStack.AutoUpdate) //nolint:staticcheck
		dst.Spec.OneAgent.CloudNativeFullStack.AppInjectionSpec = *toAppInjectSpec(src.Spec.OneAgent.CloudNativeFullStack.AppInjectionSpec)
	case src.OneAgent().IsApplicationMonitoringMode():
		dst.Spec.OneAgent.ApplicationMonitoring = &oneagentlatest.ApplicationMonitoringSpec{}
		dst.Spec.OneAgent.ApplicationMonitoring.Version = src.Spec.OneAgent.ApplicationMonitoring.Version //nolint:staticcheck
		dst.Spec.OneAgent.ApplicationMonitoring.AppInjectionSpec = *toAppInjectSpec(src.Spec.OneAgent.ApplicationMonitoring.AppInjectionSpec)
	case src.OneAgent().IsHostMonitoringMode():
		dst.Spec.OneAgent.HostMonitoring = toHostInjectSpec(*src.Spec.OneAgent.HostMonitoring)
		dynakubelatest.NewRemovedFields(dst.Annotations).AutoUpdate.Set(src.Spec.OneAgent.HostMonitoring.AutoUpdate) //nolint:staticcheck
	}

	dst.Spec.OneAgent.HostGroup = src.Spec.OneAgent.HostGroup
}

func (src *DynaKube) toTemplatesSpec(dst *dynakubelatest.DynaKube) {
	dst.Spec.Templates.LogMonitoring = toLogMonitoringTemplate(src.Spec.Templates.LogMonitoring)
	dst.Spec.Templates.KSPMNodeConfigurationCollector = toKSPMNodeConfigurationCollectorTemplate(src.Spec.Templates.KSPMNodeConfigurationCollector)
	dst.Spec.Templates.OpenTelemetryCollector = toOpenTelemetryCollectorTemplate(dst, src.Spec.Templates.OpenTelemetryCollector)
	dst.Spec.Templates.ExtensionExecutionController = toExtensionControllerTemplate(src.Spec.Templates.ExtensionExecutionController)
}

func toLogMonitoringTemplate(src *logmonitoring.TemplateSpec) *logmonitoringlatest.TemplateSpec {
	if src == nil {
		return nil
	}

	dst := &logmonitoringlatest.TemplateSpec{}

	dst.Annotations = src.Annotations
	dst.Labels = src.Labels
	dst.NodeSelector = src.NodeSelector
	dst.ImageRef = src.ImageRef
	dst.DNSPolicy = src.DNSPolicy
	dst.PriorityClassName = src.PriorityClassName
	dst.SecCompProfile = src.SecCompProfile
	dst.Resources = src.Resources
	dst.Tolerations = src.Tolerations
	dst.Args = src.Args

	return dst
}

func toKSPMNodeConfigurationCollectorTemplate(src kspm.NodeConfigurationCollectorSpec) kspmlatest.NodeConfigurationCollectorSpec {
	dst := kspmlatest.NodeConfigurationCollectorSpec{}

	dst.UpdateStrategy = src.UpdateStrategy
	dst.Labels = src.Labels
	dst.Annotations = src.Annotations
	dst.NodeSelector = src.NodeSelector
	dst.ImageRef = src.ImageRef
	dst.PriorityClassName = src.PriorityClassName
	dst.Resources = src.Resources
	dst.NodeAffinity = &src.NodeAffinity
	dst.Tolerations = src.Tolerations
	dst.Args = src.Args
	dst.Env = src.Env

	return dst
}

func toOpenTelemetryCollectorTemplate(dk *dynakubelatest.DynaKube, src OpenTelemetryCollectorSpec) dynakubelatest.OpenTelemetryCollectorSpec {
	dst := dynakubelatest.OpenTelemetryCollectorSpec{}

	dst.Labels = src.Labels
	dst.Annotations = src.Annotations
	dst.Replicas = src.Replicas
	dst.ImageRef = src.ImageRef

	if dst.ImageRef.String() == "" && dk.TelemetryIngest().IsEnabled() {
		dst.ImageRef.Repository = "public.ecr.aws/dynatrace/dynatrace-otel-collector"
		dst.ImageRef.Tag = "latest"

		dynakubelatest.NewRemovedFields(dk.Annotations).DefaultOTelColImage.Set(new(true))
	} else {
		// Drop any stale marker so we never signal a defaulted image when the image
		// is user-set or telemetry is disabled; otherwise ConvertFrom would wipe it.
		dynakubelatest.NewRemovedFields(dk.Annotations).DefaultOTelColImage.Set(nil)
	}

	dst.TLSRefName = src.TLSRefName //nolint:staticcheck // SA1019: deprecated field still converted to avoid data loss
	dst.Resources = src.Resources
	dst.Tolerations = src.Tolerations
	dst.TopologySpreadConstraints = src.TopologySpreadConstraints

	return dst
}

func toExtensionControllerTemplate(src extensions.ExecutionControllerSpec) extensionslatest.ExecutionControllerSpec {
	dst := extensionslatest.ExecutionControllerSpec{}

	dst.PersistentVolumeClaim = src.PersistentVolumeClaim
	dst.Labels = src.Labels
	dst.Annotations = src.Annotations
	dst.ImageRef = src.ImageRef
	dst.TLSRefName = src.TLSRefName
	dst.CustomConfig = src.CustomConfig
	dst.CustomExtensionCertificates = src.CustomExtensionCertificates
	dst.Resources = src.Resources
	dst.Tolerations = src.Tolerations
	dst.TopologySpreadConstraints = src.TopologySpreadConstraints
	dst.UseEphemeralVolume = src.UseEphemeralVolume

	return dst
}

func (src *DynaKube) toActiveGateSpec(dst *dynakubelatest.DynaKube) { //nolint:dupl
	dst.Spec.ActiveGate.Annotations = src.Spec.ActiveGate.Annotations
	dst.Spec.ActiveGate.TLSSecretName = src.Spec.ActiveGate.TLSSecretName
	dst.Spec.ActiveGate.DNSPolicy = src.Spec.ActiveGate.DNSPolicy
	dst.Spec.ActiveGate.PriorityClassName = src.Spec.ActiveGate.PriorityClassName
	dst.Spec.ActiveGate.VolumeClaimTemplate = src.Spec.ActiveGate.VolumeClaimTemplate

	dst.Spec.ActiveGate.CustomProperties = src.Spec.ActiveGate.CustomProperties
	dst.Spec.ActiveGate.NodeSelector = src.Spec.ActiveGate.NodeSelector
	dst.Spec.ActiveGate.Labels = src.Spec.ActiveGate.Labels
	dst.Spec.ActiveGate.Replicas = src.Spec.ActiveGate.Replicas
	dst.Spec.ActiveGate.Image = src.Spec.ActiveGate.Image
	dst.Spec.ActiveGate.Group = src.Spec.ActiveGate.Group
	dst.Spec.ActiveGate.Resources = src.Spec.ActiveGate.Resources
	dst.Spec.ActiveGate.Tolerations = src.Spec.ActiveGate.Tolerations
	dst.Spec.ActiveGate.Env = src.Spec.ActiveGate.Env
	dst.Spec.ActiveGate.TopologySpreadConstraints = src.Spec.ActiveGate.TopologySpreadConstraints
	dst.Spec.ActiveGate.TerminationGracePeriodSeconds = src.Spec.ActiveGate.TerminationGracePeriodSeconds
	dst.Spec.ActiveGate.UseEphemeralVolume = src.Spec.ActiveGate.UseEphemeralVolume

	dst.Spec.ActiveGate.Capabilities = make([]activegatelatest.CapabilityDisplayName, 0)
	for _, capability := range src.Spec.ActiveGate.Capabilities {
		dst.Spec.ActiveGate.Capabilities = append(dst.Spec.ActiveGate.Capabilities, activegatelatest.CapabilityDisplayName(capability))
	}
}

func (src *DynaKube) toStatus(dst *dynakubelatest.DynaKube) {
	src.toOneAgentStatus(dst)
	src.toActiveGateStatus(dst)
	dst.Status.CodeModules = oneagentlatest.CodeModulesStatus{
		VersionStatus: src.Status.CodeModules.VersionStatus,
	}

	if len(src.Status.MetadataEnrichment.Rules) > 0 {
		dst.Status.MetadataEnrichment.Rules = []metadataenrichmentlatest.Rule{}
		for _, rule := range src.Status.MetadataEnrichment.Rules {
			dst.Status.MetadataEnrichment.Rules = append(dst.Status.MetadataEnrichment.Rules,
				metadataenrichmentlatest.Rule{
					Type:   metadataenrichmentlatest.RuleType(rule.Type),
					Source: rule.Source,
					Target: rule.Target,
				})
		}
	}

	dst.Status.KSPM.TokenSecretHash = src.Status.KSPM.TokenSecretHash
	dst.Status.UpdatedTimestamp = src.Status.UpdatedTimestamp
	dst.Status.Phase = src.Status.Phase
	dst.Status.KubeSystemUUID = src.Status.KubeSystemUUID
	dst.Status.KubernetesClusterMEID = src.Status.KubernetesClusterMEID
	dst.Status.KubernetesClusterName = src.Status.KubernetesClusterName
	dst.Status.Conditions = src.Status.Conditions
}

func (src *DynaKube) toOneAgentStatus(dst *dynakubelatest.DynaKube) { //nolint:dupl
	dst.Status.OneAgent.VersionStatus = src.Status.OneAgent.VersionStatus

	dst.Status.OneAgent.Instances = map[string]oneagentlatest.Instance{}
	for key, instance := range src.Status.OneAgent.Instances {
		dst.Status.OneAgent.Instances[key] = oneagentlatest.Instance{
			PodName:   instance.PodName,
			IPAddress: instance.IPAddress,
		}
	}

	dst.Status.OneAgent.LastInstanceStatusUpdate = src.Status.OneAgent.LastInstanceStatusUpdate

	dst.Status.OneAgent.ConnectionInfo = src.Status.OneAgent.ConnectionInfoStatus.ConnectionInfo
}

func (src *DynaKube) toActiveGateStatus(dst *dynakubelatest.DynaKube) {
	dst.Status.ActiveGate.VersionStatus = src.Status.ActiveGate.VersionStatus
	dst.Status.ActiveGate.ConnectionInfo = src.Status.ActiveGate.ConnectionInfo
	dst.Status.ActiveGate.ServiceIPs = src.Status.ActiveGate.ServiceIPs
}

func toHostInjectSpec(src oneagent.HostInjectSpec) *oneagentlatest.HostInjectSpec {
	dst := &oneagentlatest.HostInjectSpec{}

	dst.Annotations = src.Annotations
	dst.Labels = src.Labels
	dst.NodeSelector = src.NodeSelector
	dst.Version = src.Version //nolint:staticcheck
	dst.Image = src.Image
	dst.DNSPolicy = src.DNSPolicy
	dst.PriorityClassName = src.PriorityClassName
	dst.SecCompProfile = src.SecCompProfile
	dst.OneAgentResources = src.OneAgentResources
	dst.Tolerations = src.Tolerations
	dst.Env = src.Env
	dst.Args = src.Args

	return dst
}

func toAppInjectSpec(src oneagent.AppInjectionSpec) *oneagentlatest.AppInjectionSpec {
	dst := &oneagentlatest.AppInjectionSpec{}

	dst.InitResources = src.InitResources
	dst.CodeModulesImage = src.CodeModulesImage
	dst.NamespaceSelector = src.NamespaceSelector

	return dst
}

func (src *DynaKube) toMetadataEnrichment(dst *dynakubelatest.DynaKube) {
	dst.Spec.MetadataEnrichment.Enabled = src.Spec.MetadataEnrichment.Enabled
	dst.Spec.MetadataEnrichment.NamespaceSelector = src.Spec.MetadataEnrichment.NamespaceSelector
}

func (src *DynaKube) toTelemetryIngestSpec(dst *dynakubelatest.DynaKube) {
	if src.Spec.TelemetryIngest != nil {
		dst.Spec.TelemetryIngest = &telemetryingestlatest.Spec{}
		dst.Spec.TelemetryIngest.Protocols = src.Spec.TelemetryIngest.Protocols
		dst.Spec.TelemetryIngest.ServiceName = src.Spec.TelemetryIngest.ServiceName
		dst.Spec.TelemetryIngest.TLSRefName = src.Spec.TelemetryIngest.TLSRefName
	} else {
		dst.Spec.TelemetryIngest = nil
	}
}
