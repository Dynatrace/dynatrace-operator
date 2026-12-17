// Copyright Dynatrace LLC
// SPDX-License-Identifier: Apache-2.0

// +kubebuilder:object:generate=true
// +groupName=dynatrace.com
// +versionName=v1beta6

package dynakube

import (
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/activegate"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/extensions"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/kspm"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/kubemon"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/logmonitoring"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/metadataenrichment"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/oneagent"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/otlp"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/latest/dynakube/telemetryingest"
	"github.com/Dynatrace/dynatrace-operator/pkg/api/types"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// NZFallbackMode defines what happens when the configured network zone is not available.
type NZFallbackMode string

const (
	// NZFallbackModeDefault falls back to the default network zone.
	NZFallbackModeDefault NZFallbackMode = "default"
	// NZFallbackModeNone does not fall back to any network zone.
	NZFallbackModeNone NZFallbackMode = "none"
	// NZFallbackModeAny falls back to any network zone.
	NZFallbackModeAny NZFallbackMode = "any"
	// NetworkZoneDefault is the name of the default network zone.
	NetworkZoneDefault = "default"
)

// OperatorManagedNetworkZone configures a network zone that is created and maintained by the operator.
// +kubebuilder:object:generate=true
type OperatorManagedNetworkZone struct {
	// ID (name) of the network zone. Defaulted to "k8s-<cluster uid>".
	// +kubebuilder:validation:Optional
	ID string `json:"id,omitempty"`

	// Defines the fallback behavior when the network zone is not available. Valid values are: "", "default", "none" and "any".
	// Defaulted to "default".
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:Enum="";default;none;any
	FallbackMode NZFallbackMode `json:"fallbackMode,omitempty"`
}

// Hub tags this version as the 'source' of the conversion for controller runtime.
func (*DynaKube) Hub() {}

// TODO: Move these conditions related consts to a place where they are used, so we don't bloat this package further.
const (
	// TokenConditionType identifies the token validity condition.
	TokenConditionType string = "Tokens"

	// APITokenConditionType identifies the API Token validity condition.
	APITokenConditionType string = "APIToken"

	// DataIngestTokenConditionType identifies the DataIngest Token validity condition.
	DataIngestTokenConditionType string = "DataIngestToken"
)

// Possible reasons for APIToken conditions.
const (
	// ReasonTokenReady is set when a token has passed verifications.
	ReasonTokenReady string = "TokenReady"

	// ReasonTokenError is set when an unknown error has been found when verifying the token.
	ReasonTokenError string = "TokenError"
)

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
// +k8s:openapi-gen=true
// +kubebuilder:storageversion
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:path=dynakubes,scope=Namespaced,categories=dynatrace,shortName={dk,dks}
// +kubebuilder:printcolumn:name="ApiUrl",type=string,JSONPath=`.spec.apiUrl`
// +kubebuilder:printcolumn:name="Status",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +operator-sdk:csv:customresourcedefinitions:displayName="Dynatrace DynaKube"
// +operator-sdk:csv:customresourcedefinitions:resources={{StatefulSet,v1,},{DaemonSet,v1,},{Pod,v1,}}

// DynaKube is the Schema for the DynaKube API.
type DynaKube struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +kubebuilder:validation:Optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of DynaKube
	// +kubebuilder:validation:Required
	Spec DynaKubeSpec `json:"spec"`

	// status defines the observed state of DynaKube
	// +kubebuilder:validation:Optional
	Status DynaKubeStatus `json:"status,omitzero"`
}

// +k8s:openapi-gen=true

// DynaKubeSpec defines the desired state of DynaKube.
type DynaKubeSpec struct { //nolint:revive
	// Add custom validation using kubebuilder tags: https://book-v1.book.kubebuilder.io/beyond_basics/generating_crd.html

	// Configuration for Metadata Enrichment.
	// +kubebuilder:validation:Optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Metadata Enrichment",order=9,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:advanced"}
	MetadataEnrichment metadataenrichment.Spec `json:"metadataEnrichment,omitzero"`

	// Set custom proxy settings either directly or from a secret with the field proxy.
	// Note: Applies to Dynatrace Operator, ActiveGate, and OneAgents.
	// +kubebuilder:validation:Optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Proxy",order=3,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:advanced","urn:alm:descriptor:com.tectonic.ui:booleanSwitch"}
	Proxy *types.ValueSource `json:"proxy,omitempty"`

	// General configuration about the LogMonitoring feature.
	// +kubebuilder:validation:Optional
	LogMonitoring *logmonitoring.Spec `json:"logMonitoring,omitempty"`

	// General configuration about the KSPM feature.
	// +kubebuilder:validation:Optional
	KSPM *kspm.Spec `json:"kspm,omitempty"`

	// Configuration for thresholding Dynatrace API requests.
	// +kubebuilder:validation:Optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Dynatrace API Request Threshold",order=9,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:advanced"}
	DynatraceAPIRequestThreshold *uint16 `json:"dynatraceApiRequestThreshold,omitempty"`

	// When an (empty) ExtensionsSpec is provided, the extensions related components (extensions controller and extensions collector)
	// are deployed by the operator.
	// +kubebuilder:validation:Optional
	Extensions *extensions.Spec `json:"extensions,omitempty"`

	// When a TelemetryIngestSpec is provided, the OTEL collector is deployed by the operator.
	// +kubebuilder:validation:Optional
	TelemetryIngest *telemetryingest.Spec `json:"telemetryIngest,omitempty"`

	// Global default resource attributes applied to every component that supports resource attributes.
	// Per-component additionalResourceAttributes take precedence over these values when the same key is present in both.
	// +kubebuilder:validation:Optional
	ResourceAttributes map[string]string `json:"resourceAttributes,omitempty"`

	// Configuration for OTLP Exporter Configuration
	// +kubebuilder:validation:Optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="OTLP Exporter Configuration",order=9,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:advanced"}
	OTLPExporterConfiguration *otlp.ExporterConfigurationSpec `json:"otlpExporterConfiguration,omitempty"`

	// General configuration about OneAgent instances.
	// You can't enable more than one module (classicFullStack, cloudNativeFullStack, hostMonitoring, or applicationMonitoring).
	// +kubebuilder:validation:Optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="OneAgent",xDescriptors="urn:alm:descriptor:com.tectonic.ui:text"
	OneAgent oneagent.Spec `json:"oneAgent,omitzero"`

	// Dynatrace apiUrl, including the /api path at the end. For SaaS, set YOUR_ENVIRONMENT_ID to your environment ID. For Managed, change the apiUrl address.
	// For instructions on how to determine the environment ID and how to configure the apiUrl address, see Environment ID (https://www.dynatrace.com/support/help/get-started/monitoring-environment/environment-id).
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MaxLength=128
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="API URL",order=1,xDescriptors="urn:alm:descriptor:com.tectonic.ui:text"
	APIURL string `json:"apiUrl"`

	// Name of the secret holding the tokens used for connecting to Dynatrace.
	// +kubebuilder:validation:Optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Tenant specific secrets",order=2,xDescriptors="urn:alm:descriptor:io.kubernetes:Secret"
	Tokens string `json:"tokens,omitempty"`

	// Adds custom RootCAs from a configmap. Put the certificate under certs within your configmap.
	// Note: Applies to Dynatrace Operator, OneAgent and ActiveGate.
	// +kubebuilder:validation:Optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Trusted CAs",order=6,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:advanced","urn:alm:descriptor:io.kubernetes:ConfigMap"}
	TrustedCAs string `json:"trustedCAs,omitempty"`

	// Sets a network zone for the OneAgent and ActiveGate pods.
	// +kubebuilder:validation:Optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Network Zone",order=7,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:advanced","urn:alm:descriptor:com.tectonic.ui:text"}
	NetworkZone string `json:"networkZone,omitempty"`

	// Configures a network zone that is created and maintained by the operator.
	// Mutually exclusive with networkZone.
	// Defaulted by the operator's defaulting webhook if networkZone is not set and the DynaKube has a routing ActiveGate.
	// +kubebuilder:validation:Optional
	OperatorManagedNetworkZone *OperatorManagedNetworkZone `json:"operatorManagedNetworkZone,omitempty"`

	// Defines a custom pull secret in case you use a private registry when pulling images from the Dynatrace environment.
	// To define a custom pull secret and learn about the expected behavior, see Configure customPullSecret
	// (https://www.dynatrace.com/support/help/setup-and-configuration/setup-on-container-platforms/kubernetes/get-started-with-kubernetes-monitoring/dto-config-options-k8s#custompullsecret).
	// +kubebuilder:validation:Optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Custom PullSecret",order=8,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:advanced","urn:alm:descriptor:io.kubernetes:Secret"}
	CustomPullSecret string `json:"customPullSecret,omitempty"`

	// +kubebuilder:validation:Optional
	Templates TemplatesSpec `json:"templates,omitzero"`

	// General configuration about ActiveGate instances.
	// +kubebuilder:validation:Optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="ActiveGate",xDescriptors="urn:alm:descriptor:com.tectonic.ui:text"
	ActiveGate activegate.Spec `json:"activeGate,omitzero"`

	// Configuration for the KubernetesMonitoring operand (split-AG mode).
	// When set, a dedicated KubernetesMonitoring StatefulSet is created independently of the ActiveGate.
	// +kubebuilder:validation:Optional
	KubernetesMonitoring *kubemon.Spec `json:"kubernetesMonitoring,omitempty"`

	// Configure self-monitoring.
	// +kubebuilder:validation:Optional
	SelfMonitoring *SelfMonitoringSpec `json:"selfMonitoring,omitempty"`

	// Disable certificate check for the connection between Dynatrace Operator and the Dynatrace Cluster.
	// Set to true if you want to skip certification validation checks.
	// +kubebuilder:validation:Optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Skip Certificate Check",order=3,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:advanced","urn:alm:descriptor:com.tectonic.ui:booleanSwitch"}
	SkipCertCheck *bool `json:"skipCertCheck,omitempty"`

	// When enabled, and if Istio is installed on the Kubernetes environment, Dynatrace Operator will create the corresponding
	// VirtualService and ServiceEntry objects to allow access to the Dynatrace Cluster from the OneAgent or ActiveGate.
	// Disabled by default.
	// +kubebuilder:validation:Optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Enable Istio automatic management",order=9,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:advanced","urn:alm:descriptor:com.tectonic.ui:booleanSwitch"}
	EnableIstio *bool `json:"enableIstio,omitempty"`

	// Overrides the default registry from which Dynatrace images are pulled.
	// +kubebuilder:validation:Optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Public Registry Override",order=10,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:advanced","urn:alm:descriptor:com.tectonic.ui:text"}
	PublicRegistryOverride string `json:"publicRegistryOverride,omitempty"`

	// Configures TLS for in-cluster communication between the Operands managed by this DynaKube. Currently only affects `PrometheusMonitoring`, other Operands (e.g. OneAgent, ActiveGate, ...) will respect it in future versions.
	// +kubebuilder:validation:Optional
	// +kubebuilder:default={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="TLS",order=11,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:advanced"}
	TLS TLSSpec `json:"tls,omitzero"`
}

type TemplatesSpec struct {
	// Low-level configuration options for the LogMonitoring feature.
	// +kubebuilder:validation:Optional
	LogMonitoring *logmonitoring.TemplateSpec `json:"logMonitoring,omitempty"`
	// +kubebuilder:validation:Optional
	KSPMNodeConfigurationCollector kspm.NodeConfigurationCollectorSpec `json:"kspmNodeConfigurationCollector,omitzero"`
	// +kubebuilder:validation:Optional
	OpenTelemetryCollector OpenTelemetryCollectorSpec `json:"otelCollector,omitzero"`
	// +kubebuilder:validation:Optional
	SQLExtensionExecutor extensions.DatabaseExecutorSpec `json:"sqlExtensionExecutor,omitzero"`
	// +kubebuilder:validation:Optional
	ExtensionExecutionController extensions.ExecutionControllerSpec `json:"extensionExecutionController,omitzero"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
// +kubebuilder:object:root=true

// DynaKubeList contains a list of DynaKube.
type DynaKubeList struct { //nolint:revive
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []DynaKube `json:"items"`
}

type SelfMonitoringSpec struct {
	// Deployment

	// +kubebuilder:validation:Optional
	Replicas *int32 `json:"replicas,omitempty"`
	// +kubebuilder:validation:Optional
	Strategy appsv1.DeploymentStrategy `json:"strategy,omitzero"`

	// Pod

	// +kubebuilder:validation:Optional
	Labels map[string]string `json:"labels,omitempty"`
	// +kubebuilder:validation:Optional
	Annotations map[string]string `json:"annotations,omitempty"`
	// +kubebuilder:validation:Optional
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	// +kubebuilder:validation:Optional
	Affinity corev1.Affinity `json:"affinity,omitzero"`
	// +kubebuilder:validation:Optional
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`
	// +kubebuilder:validation:Optional
	TopologySpreadConstraints []corev1.TopologySpreadConstraint `json:"topologySpreadConstraints,omitempty"`
	// +kubebuilder:validation:Optional
	PriorityClassName string `json:"priorityClassName,omitempty"`
	// +kubebuilder:validation:Optional
	Volumes types.Volumes `json:"volumes,omitempty"`

	// Container

	// +kubebuilder:validation:Optional
	Image string `json:"image,omitempty"`
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:Enum=IfNotPresent;Always;Never
	ImagePullPolicy corev1.PullPolicy `json:"imagePullPolicy,omitempty"`
	// +kubebuilder:validation:Optional
	Args []string `json:"args,omitempty"`
	// +kubebuilder:validation:Optional
	Resources corev1.ResourceRequirements `json:"resources,omitzero"`
	// +kubebuilder:validation:Optional
	VolumeMounts []corev1.VolumeMount `json:"volumeMounts,omitempty"`
}

type TLSMode string

const (
	TLSModeAutomatic TLSMode = "automatic"
	TLSModeOff       TLSMode = "off"
)

type TLSSpec struct {
	// Enables/disables TLS encryption for in-cluster Operand traffic.
	// +kubebuilder:validation:Enum=off;automatic
	// +kubebuilder:validation:Optional
	// +kubebuilder:default:=automatic
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="TLS Mode",order=12,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:automatic","urn:alm:descriptor:com.tectonic.ui:select:off"}
	Mode TLSMode `json:"mode,omitzero"`
}
