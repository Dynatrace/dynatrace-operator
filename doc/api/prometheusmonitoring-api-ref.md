## PrometheusMonitoring schema

### .spec

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`dynaKubeName`||-|string|
|`publicRegistryOverride`||-|string|

### .spec.gateway

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`annotations`||-|object|
|`args`||-|array|
|`env`||-|array|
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

### .spec.scraper

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`annotations`||-|object|
|`args`||-|array|
|`env`||-|array|
|`image`||-|string|
|`imagePullPolicy`||-|string|
|`labels`||-|object|
|`nodeSelector`||-|object|
|`priorityClassName`||-|string|
|`replicas`||-|integer|
|`resources`||-|object|
|`targetsPollInterval`||60s|string|
|`tolerations`||-|array|
|`topologySpreadConstraints`||-|array|
|`volumeMounts`||-|array|
|`volumes`||-|array|

### .spec.targetAllocator

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`annotations`||-|object|
|`args`||-|array|
|`customResourceNamespaceSelector`||-|object|
|`customResourceSelector`||{'matchLabels': {'prometheus.dynatrace.com': 'true'}}|object|
|`env`||-|array|
|`image`||-|string|
|`imagePullPolicy`||-|string|
|`labels`||-|object|
|`nodeSelector`||-|object|
|`priorityClassName`||-|string|
|`replicas`||-|integer|
|`resources`||-|object|
|`scrapeInterval`||60s|string|
|`tolerations`||-|array|
|`topologySpreadConstraints`||-|array|
|`volumeMounts`||-|array|
|`volumes`||-|array|

### .spec.scraper.strategy

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`type`||-|string|

### .spec.gateway.updateStrategy

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`type`||-|string|

### .spec.targetAllocator.strategy

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`type`||-|string|

### .spec.gateway.affinity.podAffinity

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`preferredDuringSchedulingIgnoredDuringExecution`||-|array|
|`requiredDuringSchedulingIgnoredDuringExecution`||-|array|

### .spec.scraper.affinity.podAffinity

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`preferredDuringSchedulingIgnoredDuringExecution`||-|array|
|`requiredDuringSchedulingIgnoredDuringExecution`||-|array|

### .spec.gateway.affinity.nodeAffinity

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`preferredDuringSchedulingIgnoredDuringExecution`||-|array|
|`requiredDuringSchedulingIgnoredDuringExecution`||-|object|

### .spec.scraper.affinity.nodeAffinity

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`preferredDuringSchedulingIgnoredDuringExecution`||-|array|
|`requiredDuringSchedulingIgnoredDuringExecution`||-|object|

### .spec.scraper.strategy.rollingUpdate

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`maxSurge`||-|integer or string|
|`maxUnavailable`||-|integer or string|

### .spec.gateway.affinity.podAntiAffinity

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`preferredDuringSchedulingIgnoredDuringExecution`||-|array|
|`requiredDuringSchedulingIgnoredDuringExecution`||-|array|

### .spec.scraper.affinity.podAntiAffinity

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`preferredDuringSchedulingIgnoredDuringExecution`||-|array|
|`requiredDuringSchedulingIgnoredDuringExecution`||-|array|

### .spec.gateway.updateStrategy.rollingUpdate

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`maxUnavailable`||-|integer or string|
|`partition`||-|integer|

### .spec.targetAllocator.affinity.podAffinity

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`preferredDuringSchedulingIgnoredDuringExecution`||-|array|
|`requiredDuringSchedulingIgnoredDuringExecution`||-|array|

### .spec.targetAllocator.affinity.nodeAffinity

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`preferredDuringSchedulingIgnoredDuringExecution`||-|array|
|`requiredDuringSchedulingIgnoredDuringExecution`||-|object|

### .spec.targetAllocator.strategy.rollingUpdate

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`maxSurge`||-|integer or string|
|`maxUnavailable`||-|integer or string|

### .spec.targetAllocator.affinity.podAntiAffinity

|Parameter|Description|Default value|Data type|
|:-|:-|:-|:-|
|`preferredDuringSchedulingIgnoredDuringExecution`||-|array|
|`requiredDuringSchedulingIgnoredDuringExecution`||-|array|
