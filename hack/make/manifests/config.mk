CRD_BASE_OPTIONS := crd:crdVersions=v1,ignoreUnexportedFields=true
# DynaKube strips all descriptions to stay within etcd's 1 MB object size limit
# and the 256KiB limit of the last-applied-configuration annotation used by client-side `kubectl apply`.
CRD_STRIP_DESC := $(CRD_BASE_OPTIONS),maxDescLen=0
# Smaller CRDs (EdgeConnect, PrometheusMonitoring) keep their descriptions, except for the ones listed below.
CRD_KEEP_DESC := $(CRD_BASE_OPTIONS)
# The PrometheusMonitoring CRD embeds Kubernetes pod-spec types. Their descriptions are stripped after generation,
# otherwise the CRD exceeds the annotation limit mentioned above and `kubectl apply` fails.
CRD_PROMETHEUS_FILE := config/crd/bases/dynatrace.com_prometheusmonitorings.yaml
CRD_PROMETHEUS_STRIP_DESC_FIELDS := volumes,volumeMounts,env,affinity,tolerations,topologySpreadConstraints,resources

# Auto-discover versioned packages per CRD kind: pkg/api/<version>/<kind>.
# New API versions under that kind are picked up automatically when their directories are added.
# Excludes pkg/api/validation/* which holds validation logic, not CRD type definitions.
CRD_PATHS_DYNAKUBE := $(foreach d,$(filter-out pkg/api/validation/%,$(wildcard pkg/api/*/dynakube)),paths=./$d/...)
CRD_PATHS_KEEP_DESC := $(foreach d,$(wildcard pkg/api/v1alpha*),paths=./$d/...)

OLM ?= false

HELM_CHART_DEFAULT_DIR=config/helm/chart/default
HELM_TEMPLATES_DIR=$(HELM_CHART_DEFAULT_DIR)/templates
HELM_CRD_DIR=$(HELM_TEMPLATES_DIR)/Common/crd

MANIFESTS_DIR=config/deploy/
RELEASE_CRD_YAML=config/deploy/dynatrace-operator-crd.yaml

KUBERNETES_CORE_YAML=$(MANIFESTS_DIR)kubernetes/kubernetes.yaml
KUBERNETES_CSIDRIVER_YAML=$(MANIFESTS_DIR)kubernetes/kubernetes-csi.yaml

OPENSHIFT_CORE_YAML=$(MANIFESTS_DIR)openshift/openshift.yaml
OPENSHIFT_CSIDRIVER_YAML=$(MANIFESTS_DIR)openshift/openshift-csi.yaml

ifeq ($(shell echo $CHART_VERSION),)
	ifneq ($(shell git branch --show-current | grep "^release-"),)
		# if the current branch is a release branch
		ifneq ($(shell grep "^version:" $(HELM_CHART_DEFAULT_DIR)/Chart.yaml | grep snapshot),)
			CHART_VERSION=$(shell git branch --show-current | cut -d'-' -f2-).0
		else
			CHART_VERSION=
		endif
	else ifeq ($(shell git branch --show-current), main)
		# if the current branch is the main branch
		CHART_VERSION=0.0.0-snapshot
	else
		# otherwise do not change Chart.yaml
		CHART_VERSION=
	endif
endif
