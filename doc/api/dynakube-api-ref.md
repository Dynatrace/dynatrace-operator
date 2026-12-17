## DynaKube schema

### .spec

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`apiUrl`||-|string|
|`customPullSecret`||-|string|
|`dynatraceApiRequestThreshold`||-|integer|
|`enableIstio`||-|boolean|
|`networkZone`||-|string|
|`proxy`||-|object|
|`publicRegistryOverride`||-|string|
|`resourceAttributes`||-|object|
|`skipCertCheck`||-|boolean|
|`tokens`||-|string|
|`trustedCAs`||-|string|

### .spec.tls

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`mode`||automatic|string|

### .spec.kspm

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`mappedHostPaths`||-|array|

### .spec.oneAgent

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`hostGroup`||-|string|

### .spec.activeGate

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`annotations`||-|object|
|`capabilities`||-|array|
|`customProperties`||-|object|
|`dnsPolicy`||-|string|
|`env`||-|array|
|`group`||-|string|
|`image`||-|string|
|`imagePullPolicy`||-|string|
|`labels`||-|object|
|`nodeSelector`||-|object|
|`priorityClassName`||-|string|
|`replicas`||-|integer|
|`resources`||-|object|
|`terminationGracePeriodSeconds`||-|integer|
|`tlsSecretName`||-|string|
|`tolerations`||-|array|
|`topologySpreadConstraints`||-|array|
|`useEphemeralVolume`||-|boolean|
|`volumeMounts`||-|array|
|`volumes`||-|array|

### .spec.extensions

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`databases`||-|array|

### .spec.logMonitoring

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`ingestRuleMatchers`||-|array|

### .spec.selfMonitoring

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`annotations`||-|object|
|`args`||-|array|
|`image`||-|string|
|`imagePullPolicy`||-|string|
|`labels`||-|object|
|`nodeSelector`||-|object|
|`priorityClassName`||-|string|
|`replicas`||-|integer|
|`resources`||-|object|
|`tolerations`||-|array|
|`topologySpreadConstraints`||-|array|
|`volumeMounts`||-|array|
|`volumes`||-|array|

### .spec.telemetryIngest

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`protocols`||-|array|
|`serviceName`||-|string|
|`tlsRefName`||-|string|

### .spec.metadataEnrichment

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`enabled`||-|boolean|
|`initResources`||-|object|
|`namespaceSelector`||-|object|

### .spec.oneAgent.hostMonitoring

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`additionalResourceAttributes`||-|object|
|`annotations`||-|object|
|`args`||-|array|
|`dnsPolicy`||-|string|
|`env`||-|array|
|`image`||-|string|
|`imagePullPolicy`||-|string|
|`labels`||-|object|
|`nodeSelector`||-|object|
|`oneAgentResources`||-|object|
|`priorityClassName`||-|string|
|`secCompProfile`||-|string|
|`storageHostPath`||-|string|
|`tolerations`||-|array|
|`version`||-|string|

### .spec.selfMonitoring.strategy

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`type`||-|string|

### .spec.templates.logMonitoring

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`annotations`||-|object|
|`args`||-|array|
|`dnsPolicy`||-|string|
|`labels`||-|object|
|`nodeSelector`||-|object|
|`priorityClassName`||-|string|
|`resources`||-|object|
|`secCompProfile`||-|string|
|`tolerations`||-|array|

### .spec.templates.otelCollector

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`annotations`||-|object|
|`args`||-|array|
|`labels`||-|object|
|`nodeSelector`||-|object|
|`replicas`||-|integer|
|`resources`||-|object|
|`tlsRefName`||-|string|
|`tolerations`||-|array|
|`topologySpreadConstraints`||-|array|

### .spec.activeGate.rollingUpdate

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`maxUnavailable`||-|integer or string|
|`partition`||-|integer|

### .spec.oneAgent.classicFullStack

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`additionalResourceAttributes`||-|object|
|`annotations`||-|object|
|`args`||-|array|
|`dnsPolicy`||-|string|
|`env`||-|array|
|`image`||-|string|
|`imagePullPolicy`||-|string|
|`labels`||-|object|
|`nodeSelector`||-|object|
|`oneAgentResources`||-|object|
|`priorityClassName`||-|string|
|`secCompProfile`||-|string|
|`storageHostPath`||-|string|
|`tolerations`||-|array|
|`version`||-|string|

### .spec.otlpExporterConfiguration

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`additionalResourceAttributes`||-|object|
|`namespaceSelector`||-|object|
|`overrideEnvVars`||-|boolean|

### .spec.operatorManagedNetworkZone

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`fallbackMode`||-|string|
|`id`||-|string|

### .spec.oneAgent.cloudNativeFullStack

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`additionalResourceAttributes`||-|object|
|`annotations`||-|object|
|`args`||-|array|
|`codeModulesImage`||-|string|
|`codeModulesImagePullPolicy`||-|string|
|`dnsPolicy`||-|string|
|`env`||-|array|
|`image`||-|string|
|`imagePullPolicy`||-|string|
|`initResources`||-|object|
|`labels`||-|object|
|`namespaceSelector`||-|object|
|`nodeSelector`||-|object|
|`oneAgentResources`||-|object|
|`priorityClassName`||-|string|
|`secCompProfile`||-|string|
|`storageHostPath`||-|string|
|`tolerations`||-|array|
|`version`||-|string|

### .spec.activeGate.volumeClaimTemplate

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`accessModes`||-|array|
|`dataSource`||-|object|
|`resources`||-|object|
|`selector`||-|object|
|`storageClassName`||-|string|
|`volumeAttributesClassName`||-|string|
|`volumeMode`||-|string|
|`volumeName`||-|string|

### .spec.oneAgent.applicationMonitoring

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`additionalResourceAttributes`||-|object|
|`codeModulesImage`||-|string|
|`codeModulesImagePullPolicy`||-|string|
|`initResources`||-|object|
|`namespaceSelector`||-|object|
|`version`||-|string|

### .spec.templates.sqlExtensionExecutor

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`tolerations`||-|array|

### .spec.templates.logMonitoring.imageRef

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`digest`||-|string|
|`pullPolicy`||-|string|
|`repository`||-|string|
|`tag`||-|string|

### .spec.templates.otelCollector.imageRef

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`digest`||-|string|
|`pullPolicy`||-|string|
|`repository`||-|string|
|`tag`||-|string|

### .spec.otlpExporterConfiguration.signals

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`logs`||-|object|
|`metrics`||-|object|
|`traces`||-|object|

### .spec.selfMonitoring.affinity.podAffinity

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`preferredDuringSchedulingIgnoredDuringExecution`||-|array|
|`requiredDuringSchedulingIgnoredDuringExecution`||-|array|

### .spec.selfMonitoring.affinity.nodeAffinity

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`preferredDuringSchedulingIgnoredDuringExecution`||-|array|
|`requiredDuringSchedulingIgnoredDuringExecution`||-|object|

### .spec.oneAgent.hostMonitoring.rollingUpdate

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`maxSurge`||-|integer or string|
|`maxUnavailable`||-|integer or string|

### .spec.selfMonitoring.strategy.rollingUpdate

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`maxSurge`||-|integer or string|
|`maxUnavailable`||-|integer or string|

### .spec.templates.logMonitoring.rollingUpdate

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`maxSurge`||-|integer or string|
|`maxUnavailable`||-|integer or string|

### .spec.templates.extensionExecutionController

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`annotations`||-|object|
|`customConfig`||-|string|
|`customExtensionCertificates`||-|string|
|`labels`||-|object|
|`resources`||-|object|
|`tlsRefName`||-|string|
|`tolerations`||-|array|
|`topologySpreadConstraints`||-|array|
|`useEphemeralVolume`||-|boolean|

### .spec.oneAgent.classicFullStack.rollingUpdate

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`maxSurge`||-|integer or string|
|`maxUnavailable`||-|integer or string|

### .spec.selfMonitoring.affinity.podAntiAffinity

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`preferredDuringSchedulingIgnoredDuringExecution`||-|array|
|`requiredDuringSchedulingIgnoredDuringExecution`||-|array|

### .spec.templates.sqlExtensionExecutor.imageRef

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`digest`||-|string|
|`pullPolicy`||-|string|
|`repository`||-|string|
|`tag`||-|string|

### .spec.templates.kspmNodeConfigurationCollector

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`annotations`||-|object|
|`args`||-|array|
|`env`||-|array|
|`labels`||-|object|
|`nodeSelector`||-|object|
|`priorityClassName`||-|string|
|`resources`||-|object|
|`tolerations`||-|array|

### .spec.oneAgent.cloudNativeFullStack.rollingUpdate

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`maxSurge`||-|integer or string|
|`maxUnavailable`||-|integer or string|

### .spec.activeGate.volumeClaimTemplate.dataSourceRef

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`apiGroup`||-|string|
|`kind`||-|string|
|`name`||-|string|
|`namespace`||-|string|

### .spec.templates.extensionExecutionController.imageRef

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`digest`||-|string|
|`pullPolicy`||-|string|
|`repository`||-|string|
|`tag`||-|string|

### .spec.templates.kspmNodeConfigurationCollector.imageRef

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`digest`||-|string|
|`pullPolicy`||-|string|
|`repository`||-|string|
|`tag`||-|string|

### .spec.templates.kspmNodeConfigurationCollector.nodeAffinity

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`preferredDuringSchedulingIgnoredDuringExecution`||-|array|
|`requiredDuringSchedulingIgnoredDuringExecution`||-|object|

### .spec.templates.kspmNodeConfigurationCollector.updateStrategy

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`type`||-|string|

### .spec.templates.extensionExecutionController.persistentVolumeClaim

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`accessModes`||-|array|
|`dataSource`||-|object|
|`resources`||-|object|
|`selector`||-|object|
|`storageClassName`||-|string|
|`volumeAttributesClassName`||-|string|
|`volumeMode`||-|string|
|`volumeName`||-|string|

### .spec.templates.kspmNodeConfigurationCollector.updateStrategy.rollingUpdate

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`maxSurge`||-|integer or string|
|`maxUnavailable`||-|integer or string|

### .spec.templates.extensionExecutionController.persistentVolumeClaim.dataSourceRef

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`apiGroup`||-|string|
|`kind`||-|string|
|`name`||-|string|
|`namespace`||-|string|
