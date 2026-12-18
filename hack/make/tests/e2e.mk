GOTESTFLAGS := -v -count 1 -tags e2e
GOTESTCMD := go test $(GOTESTFLAGS)

GOTESTSUMFLAGS = \
	--format github-actions \
	--junitfile results/$(notdir $(@D)).xml \
	--jsonfile-timing-events results/$(notdir $(@D)).jsonfile-timing-events.log

## Start a test and save the result to an xml file
test/e2e/%/publish:
	@make GOTESTCMD='gotestsum $(GOTESTSUMFLAGS) -- $(GOTESTFLAGS)' $(@D)

## Start a test and skip TEARDOWN steps if it fails
test/e2e/%/debug:
	@make SKIPCLEANUP="-args --fail-fast" $(@D)

## Start a test but using OLM bundle instead of helm install
test/e2e/%/olm:
	@make OLM=true $(@D)

## Start a test but using FIPS image
test/e2e/%/fips:
	@make FIPS=true $(@D)

## Run any e2e test with platform token
test/e2e/%/platform-token:
	@make USE_PLATFORM_TOKEN=true $(@D)

## Run any e2e test with phase 3 tenant
test/e2e/%/phase3:
	@make USE_TENANT_PHASE3=true USE_PLATFORM_TOKEN=true $(@D)

## Run standard, no-csi, istio and release e2e tests
test/e2e:
	RC=0; \
	make test/e2e/deploy || RC=1; \
	make test/e2e/standard  || RC=1; \
	make test/e2e/no-csi || RC=1; \
	make test/e2e/istio  || RC=1; \
	make test/e2e/release || RC=1; \
	exit $$RC

## Run standard, no-csi, istio and release e2e tests with /publish
test/e2e-publish:
	RC=0; \
	make test/e2e/deploy/publish || RC=1; \
	make test/e2e/standard/publish || RC=1; \
	make test/e2e/no-csi/publish || RC=1; \
	make test/e2e/istio/publish || RC=1; \
	make test/e2e/release/publish || RC=1; \
	exit $$RC

## Run kind-compatible smoke tests.
test/e2e/smoke:
	RC=0; \
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi \
		-run '^TestNoCSI_(activegate|metadata_enrichment|enrichment_rules|resource_attributes_logmon_only|resource_attributes_metadata_only|resource_attributes_otlp|logmonitoring|telemetryingest_w_public_ag|telemetryingest_w_otel_collector_endpoint_tls|telemetryingest_configuration_update|kspm)$$' $(SKIPCLEANUP) || RC=1; \
	exit $$RC

## Run standard e2e test only
test/e2e/standard:
	$(GOTESTCMD) -timeout 200m ./test/e2e/scenarios/standard $(SKIPCLEANUP)

## Run istio e2e test only
test/e2e/istio:
	$(GOTESTCMD) -timeout 200m ./test/e2e/scenarios/istio $(SKIPCLEANUP)

## Run no-csi e2e test only
test/e2e/no-csi:
	PROMETHEUS_CRDS=true $(GOTESTCMD) -timeout 200m ./test/e2e/scenarios/nocsi $(SKIPCLEANUP)

## Run release e2e test only
test/e2e/release:
	$(GOTESTCMD) -timeout 120m ./test/e2e/scenarios/release $(SKIPCLEANUP)

## Run telemetryIngest e2e tests with released operators only
test/e2e/release/telemetryingest:
	$(GOTESTCMD) -timeout 40m ./test/e2e/scenarios/release -run "^TestRelease_telemetryingest_" $(SKIPCLEANUP)

## Run deploy e2e test
test/e2e/deploy:
	$(GOTESTCMD) -timeout 60m ./test/e2e/scenarios/deploy $(SKIPCLEANUP)

## Run deploy e2e test deployer permissions
test/e2e/deploy/permissions:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/deploy -run "permissions" $(SKIPCLEANUP)

## Run deploy e2e test manifest
test/e2e/deploy/manifests:
	MANIFESTS=true $(GOTESTCMD) -timeout 40m ./test/e2e/scenarios/deploy -run "manifest" $(SKIPCLEANUP)

## Run deploy e2e test manifest kubernetes
test/e2e/deploy/manifests/kubernetes:
	MANIFESTS=true $(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/deploy -run "manifest_kubernetes" $(SKIPCLEANUP)

## Run deploy e2e test manifest openshift
test/e2e/deploy/manifests/openshift:
	MANIFESTS=true $(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/deploy -run "manifest_openshift" $(SKIPCLEANUP)

## Runs ActiveGate e2e test only
test/e2e/activegate:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "activegate" $(SKIPCLEANUP)

## Runs ActiveGate e2e test only
test/e2e/activegate/no-update-meid:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "no_update_meid" $(SKIPCLEANUP)

## Runs ActiveGate proxy e2e test only
test/e2e/activegate/proxy:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/istio -run "activegate" $(SKIPCLEANUP)

## Runs ActiveGate scaling e2e test only
test/e2e/activegate/scaling:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "activegate_scaling" $(SKIPCLEANUP)

## Runs ClassicFullStack e2e test only
test/e2e/classic:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "classic"  $(SKIPCLEANUP)

## Runs ClassicFullStack switch mode e2e test only
test/e2e/classic/switchmodes:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "classic_to_cloudnative"  $(SKIPCLEANUP)

## Runs CloudNative codemodules e2e test only
test/e2e/cloudnative/codemodules:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "cloudnative_codemodules_image" $(SKIPCLEANUP)

## Runs CloudNative codemodules cleanup e2e test only, verifies that injected pods keep their agent files across a codemodule upgrade
test/e2e/cloudnative/codemodules-cleanup:
	$(GOTESTCMD) -timeout 40m ./test/e2e/scenarios/standard -run "codemodules_cleanup_keeps_mounted" $(SKIPCLEANUP)

## Runs CloudNative codemodules e2e migrate to image only
test/e2e/cloudnative/codemodules-migrate-to-image:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "codemodules_migrate_to_image" $(SKIPCLEANUP)

## Runs CloudNative codemodules e2e migrate to node-image-pull only
test/e2e/cloudnative/codemodules-migrate-to-node-image-pull:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "codemodules_migrate_to_node_image_pull" $(SKIPCLEANUP)

## Run CloudNative codemodules e2e migrate to image only and node-image-pull
test/e2e/cloudnative/codemodules-migrate-to:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "codemodules_migrate_to" $(SKIPCLEANUP)

## Runs CloudNative codemodules-with-proxy e2e test only
test/e2e/cloudnative/codemodules-with-proxy:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/istio -run "codemodules_with_proxy_no_certs" $(SKIPCLEANUP)

## Runs CloudNative codemodules e2e test with proxy and AG custom certificate
test/e2e/cloudnative/codemodules-with-proxy-and-ag-cert:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/istio -run "codemodules_with_proxy_and_ag_cert" $(SKIPCLEANUP)

## Runs CloudNative codemodules e2e test with proxy and automatically created AG certificate
test/e2e/cloudnative/codemodules-with-proxy-and-auto-ag-cert:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/istio -run "codemodules_with_proxy_and_auto_ag_cert" $(SKIPCLEANUP)

## Runs CloudNative codemodules e2e test with proxy and AG custom certificates
test/e2e/cloudnative/codemodules-with-proxy-custom-ca-ag-cert:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/istio -run "codemodules_with_proxy_custom_ca_ag_cert"  $(SKIPCLEANUP)

## Runs CloudNative codemodules e2e test with proxy and automatically created AG certificates
test/e2e/cloudnative/codemodules-with-proxy-custom-ca-auto-ag-cert:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/istio -run "codemodules_with_proxy_custom_ca_auto_ag_cert" $(SKIPCLEANUP)

## Runs CloudNative automatic injection disabled e2e test only
test/e2e/cloudnative/disabledautoinjection:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "cloudnative_disabled_auto_inject" $(SKIPCLEANUP)

## Runs CloudNative default e2e test only
test/e2e/cloudnative/default:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "cloudnative" $(SKIPCLEANUP)

## Runs CloudNative istio e2e test only
test/e2e/cloudnative/istio:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/istio -run "cloudnative" $(SKIPCLEANUP)

## Runs CloudNative network problem e2e test only
test/e2e/cloudnative/resilience:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/istio -run "cloudnative_csi_resilience" $(SKIPCLEANUP)

## Runs Classic/CloudNative mode switching tests
test/e2e/cloudnative/switchmodes:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "cloudnative_to_classic" $(SKIPCLEANUP)

## Runs CloudNative CSI migration e2e test only
test/e2e/cloudnative/csi-migration:
	$(GOTESTCMD) -timeout 40m ./test/e2e/scenarios/standard -run "cloudnative_csi_migration" $(SKIPCLEANUP)

## Runs manifest-based operator upgrade e2e tests (install released version → upgrade to current build via kubectl apply)
test/e2e/manifest/upgrade:
	MANIFESTS=true $(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/release -run "operator_upgrade" $(SKIPCLEANUP)

## Runs helm-based operator upgrade e2e test only
test/e2e/helm/upgrade:
	$(GOTESTCMD) -timeout 60m ./test/e2e/scenarios/release -run "operator_upgrade" $(SKIPCLEANUP)

test/e2e/token/upgrade:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/release -run "token_upgrade" $(SKIPCLEANUP)

## Runs DatabaseExecutor related e2e tests
test/e2e/extensions/dbexecutor:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "extensions_db_executor" $(SKIPCLEANUP)

## Runs DatabaseExecutor scaling e2e test only
test/e2e/extensions/dbexecutor/scaling:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "extensions_db_executor_scaling" $(SKIPCLEANUP)

## Runs Application Monitoring metadata-enrichment e2e test only
test/e2e/applicationmonitoring/metadataenrichment:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "metadata_enrichment" $(SKIPCLEANUP)

## Runs Application Monitoring enrichment-rules e2e test only
test/e2e/applicationmonitoring/enrichment-rules:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "enrichment_rules" $(SKIPCLEANUP)

## Runs Application Monitoring otlp-exporter-configuration e2e test only
test/e2e/applicationmonitoring/otlpexporterconfiguration:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "otlp_exporter_configuration" $(SKIPCLEANUP)

## Runs Application Monitoring label version detection e2e test only
test/e2e/applicationmonitoring/labelversion:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "label_version" $(SKIPCLEANUP)

## Runs Application Monitoring readonly csi-volume e2e test only
test/e2e/applicationmonitoring/readonlycsivolume:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "app_read_only_csi_volume" $(SKIPCLEANUP)

## Runs Application Monitoring without CSI e2e test only
test/e2e/applicationmonitoring/withoutcsi:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "app_monitoring_without_csi" $(SKIPCLEANUP)

## Runs Application Monitoring bootstrapper with CSI e2e test only
test/e2e/applicationmonitoring/bootstrapper-csi:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "node_image_pull_with_csi" $(SKIPCLEANUP)

## Runs Application Monitoring bootstrapper with no CSI e2e test only
test/e2e/applicationmonitoring/bootstrapper-no-csi:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "node_image_pull_with_no_csi" $(SKIPCLEANUP)

## Runs PGC bootstrapper tests for CloudNativeFullStack (both CSI and no-CSI)
test/e2e/cloudnative/pgc-bootstrapper:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "pgc_with_fullstack" $(SKIPCLEANUP)
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "pgc_with_fullstack" $(SKIPCLEANUP)

## Runs PGC e2e tests for all OneAgent modes (HostMonitoring and CloudNativeFullStack)
test/e2e/pgc:
	$(MAKE) test/e2e/cloudnative/pgc-bootstrapper
	$(MAKE) test/e2e/cloudnative/pgc-hostagent
	$(MAKE) test/e2e/hostmonitoring/pgc

## Runs all public registry images e2e tests
test/e2e/publicregistry:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "public_registry_images" $(SKIPCLEANUP)

## Runs public registry images e2e test with tag-based image references only
test/e2e/publicregistry/tag:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "public_registry_images_tag$$" $(SKIPCLEANUP)

## Runs public registry images e2e test with digest-based image references only
test/e2e/publicregistry/digest:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "public_registry_images_digest" $(SKIPCLEANUP)

## Runs public registry images e2e test with both tag and digest set, verifying tag is used as version label
test/e2e/publicregistry/tag-and-digest:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "public_registry_images_tag_and_digest" $(SKIPCLEANUP)

## Runs all use-public-registry e2e scenarios — OneAgent / ActiveGate / CodeModules,
## each with and without publicRegistryOverride (OA + AG on standard, CodeModules on nocsi)
test/e2e/usepublicregistry:
	RC=0; \
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/standard -run "use_public_registry" $(SKIPCLEANUP) || RC=1; \
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/nocsi -run "use_public_registry" $(SKIPCLEANUP) || RC=1; \
	exit $$RC

## Runs only use-public-registry OneAgent scenarios (with and without publicRegistryOverride)
test/e2e/usepublicregistry/oneagent:
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/standard -run "use_public_registry_oneagent" $(SKIPCLEANUP)

## Runs only use-public-registry ActiveGate scenarios (with and without publicRegistryOverride)
test/e2e/usepublicregistry/activegate:
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/standard -run "use_public_registry_activegate" $(SKIPCLEANUP)

## Runs only use-public-registry CodeModules scenarios (with and without publicRegistryOverride, requires no-csi)
test/e2e/usepublicregistry/codemodules:
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/nocsi -run "use_public_registry_codemodules" $(SKIPCLEANUP)
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/standard -run "use_public_registry_codemodules_with_csi" $(SKIPCLEANUP)

test/e2e/usepublicregistry/dbexecutor:
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/nocsi -run "use_public_registry_db_executor" $(SKIPCLEANUP)

test/e2e/usepublicregistry/logmon:
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/nocsi -run "use_public_registry_logmon" $(SKIPCLEANUP)

test/e2e/usepublicregistry/kspm:
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/nocsi -run "use_public_registry_kspm" $(SKIPCLEANUP)

test/e2e/usepublicregistry/telemetryingest:
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/nocsi -run "use_public_registry_telemetryingest" $(SKIPCLEANUP)

## Runs combined all-features test: CloudNative OA + ActiveGate + DBExecutor, each with an explicit image override, plus use-public-registry flag
test/e2e/usepublicregistry/all-features-with-image-overrides:
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/nocsi -run "use_public_registry_all_features_with_image_overrides" $(SKIPCLEANUP)

## Runs E2E tests related to propagation of resource attributes
test/e2e/resourceattributes:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "resource_attributes" $(SKIPCLEANUP)

## Runs E2E tests related to propagation of resource attributes (logmon)
test/e2e/resourceattributes/logmononly:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "resource_attributes_logmon_only" $(SKIPCLEANUP)

## Runs E2E tests related to propagation of resource attributes (metadata enrichment only)
test/e2e/resourceattributes/metadataonly:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "resource_attributes_metadata_only" $(SKIPCLEANUP)

## Runs E2E tests related to propagation of resource attributes (oneagent)
test/e2e/resourceattributes/oneagent:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "resource_attributes_oneagent" $(SKIPCLEANUP)

## Runs E2E tests related to propagation of resource attributes (otlp)
test/e2e/resourceattributes/otlp:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "resource_attributes_otlp" $(SKIPCLEANUP)

## Runs E2E tests related to propagation of resource attributes (combined)
test/e2e/resourceattributes/combined:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "resource_attributes_combined" $(SKIPCLEANUP)


## Runs SupportArchive e2e test only
test/e2e/supportarchive:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "support_archive" $(SKIPCLEANUP)

## Runs Edgeconnect e2e tests
test/e2e/edgeconnect:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "edgeconnect" $(SKIPCLEANUP)

## Runs Edgeconnect e2e base test cases
test/e2e/edgeconnect/normal:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "TestNoCSI_edgeconnect_install" $(SKIPCLEANUP)

## Runs EdgeConnect e2e test with tag-based image reference
test/e2e/edgeconnect/tag:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "TestNoCSI_edgeconnect_install_tag" $(SKIPCLEANUP)

## Runs EdgeConnect e2e test with digest-pinned image reference
test/e2e/edgeconnect/digest:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "TestNoCSI_edgeconnect_install_digest" $(SKIPCLEANUP)

## Runs Edgeconnect e2e proxy test cases
test/e2e/edgeconnect/proxy:
	$(GOTESTCMD) -timeout 20m  ./test/e2e/scenarios/nocsi -run "TestNoCSI_edgeconnect_proxy" $(SKIPCLEANUP)

## Runs EdgeConnect scaling e2e test only
test/e2e/edgeconnect/scaling:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "TestNoCSI_edgeconnect_scaling" $(SKIPCLEANUP)

## Runs e2e tests on gke-autopilot
test/e2e/gke-autopilot:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "app_metadata_enrichment|app_read_only_csi_volume|app_read_only_csi_volume|app_without_csi|activegate" $(SKIPCLEANUP)

## Runs extensions related e2e tests
test/e2e/extensions:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "extensions" $(SKIPCLEANUP)

## Runs LogMonitoring related e2e tests
test/e2e/logmonitoring:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "logmonitoring.*" $(SKIPCLEANUP)

test/e2e/logmonitoring/optionalscopes:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "logmonitoring_with_optional_scopes.*" $(SKIPCLEANUP)

## Runs Host Monitoring without CSI e2e test only
test/e2e/hostmonitoring/withoutcsi:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "host_monitoring_without_csi" $(SKIPCLEANUP)

## Runs Host Monitoring generate metadata tests
test/e2e/hostmonitoring/generate-metadata:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "host_monitoring_generate_metadata" $(SKIPCLEANUP)

## Runs Host Monitoring PGC with CSI e2e test only
test/e2e/hostmonitoring/pgc-csi:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "host_agent_pgc_host_monitoring" $(SKIPCLEANUP)

## Runs Host Monitoring PGC without CSI e2e test only
test/e2e/hostmonitoring/pgc-no-csi:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "host_agent_pgc_host_monitoring" $(SKIPCLEANUP)

## Runs Host Monitoring PGC e2e tests for both CSI and no-CSI
test/e2e/hostmonitoring/pgc:
	$(MAKE) test/e2e/hostmonitoring/pgc-csi
	$(MAKE) test/e2e/hostmonitoring/pgc-no-csi

## Runs CloudNativeFullStack host agent PGC with CSI e2e test only
test/e2e/cloudnative/pgc-hostagent-csi:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "host_agent_pgc_cloudnative" $(SKIPCLEANUP)

## Runs CloudNativeFullStack host agent PGC without CSI e2e test only
test/e2e/cloudnative/pgc-hostagent-no-csi:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "host_agent_pgc_cloudnative" $(SKIPCLEANUP)

## Runs CloudNativeFullStack host agent PGC e2e tests for both CSI and no-CSI
test/e2e/cloudnative/pgc-hostagent:
	$(MAKE) test/e2e/cloudnative/pgc-hostagent-csi
	$(MAKE) test/e2e/cloudnative/pgc-hostagent-no-csi

## Runs CloudNative default e2e test only
test/e2e/cloudnative/withoutcsi:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "cloudnative" $(SKIPCLEANUP)

## Runs TelemetryIngest related e2e tests
test/e2e/telemetryingest:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "telemetryingest_.*" $(SKIPCLEANUP)

test/e2e/telemetryingest/public-active-gate:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "telemetryingest_w_public_ag" $(SKIPCLEANUP)

test/e2e/telemetryingest/local-active-gate-and-cleanup:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "telemetryingest_w_local_ag_and_cleanup_after" $(SKIPCLEANUP)

test/e2e/telemetryingest/otel-collector-endpoint-tls:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "telemetryingest_w_otel_collector_endpoint_tls" $(SKIPCLEANUP)

test/e2e/telemetryingest/otel-collector-config-udpate:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "telemetryingest_configuration_update" $(SKIPCLEANUP)

## Runs TelemetryIngest scaling e2e test only
test/e2e/telemetryingest/scaling:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "telemetryingest_scaling" $(SKIPCLEANUP)

test/e2e/kspm:
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/nocsi -run "kspm.*" $(SKIPCLEANUP)

test/e2e/kspm/kubemon:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "kspm_with_kubemon" $(SKIPCLEANUP)

test/e2e/kspm/optionalscopes:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "kspm_with_optional_scopes" $(SKIPCLEANUP)

## Runs all Kubernetes Monitoring e2e tests
test/e2e/kubemon:
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/nocsi -run "kubemon" $(SKIPCLEANUP)

## Runs Kubernetes Monitoring split-AG provisioning, RBAC and cleanup e2e test
test/e2e/kubemon/split-ag:
	$(GOTESTCMD) -timeout 30m ./test/e2e/scenarios/nocsi -run "kubemon_split_ag" $(SKIPCLEANUP)

## Runs Kubernetes Monitoring restart-triggers e2e test
test/e2e/kubemon/restart-triggers:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "kubemon_kubemon_restart_triggers" $(SKIPCLEANUP)

test/e2e/token/migration:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "token_migration" $(SKIPCLEANUP)

test/e2e/imagevolumes:
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "TestNoCSI_image_volume_injection" $(SKIPCLEANUP)
	$(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/standard -run "TestStandard_cloudnative_image_volume_injection" $(SKIPCLEANUP)

## Runs PrometheusMonitoring e2e test only
test/e2e/prometheus-monitoring:
	PROMETHEUS_CRDS=true $(GOTESTCMD) -timeout 20m ./test/e2e/scenarios/nocsi -run "prometheus_monitoring" $(SKIPCLEANUP)
