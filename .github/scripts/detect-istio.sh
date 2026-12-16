#!/usr/bin/env bash

# Detects whether Istio is installed on the e2e test cluster and which version it runs.
# Writes `istio_version` to $GITHUB_OUTPUT (or stdout when run locally):
#   <version>                - upstream Istio (helm/istioctl)
#   <version> (OSSM <x.y.z>) - Red Hat OpenShift Service Mesh 3 (Sail operator + registry.redhat.io image + servicemeshoperator CSV)
#   <version> (Sail)         - community Sail operator
#   none                     - no istiod deployment on the cluster
#   n/a                      - could not be determined (no kubeconfig, cluster unreachable, ...)
# Never fails, so a missing Istio can't turn the e2e job red.

set -u -o pipefail

# Always the test cluster's kubeconfig written by run-e2e-tests.sh, never an inherited KUBECONFIG (that may point to the FLC cluster).
KUBECONFIG="${E2E_KUBECONFIG:-${RUNNER_TEMP:-/tmp}/environment-kubeconfig}"
export KUBECONFIG

write_output() {
  # the value ends up in $GITHUB_ENV and the Slack payload, keep only version-like characters
  local value="${1//[^A-Za-z0-9._+() \/-]/}"
  echo "Istio: $value"
  if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
    echo "istio_version=$value" >> "$GITHUB_OUTPUT"
  fi
  exit 0
}

deployment_field() {
  kubectl get deployment "$istiod" -n "$namespace" -o jsonpath="$1" 2> /dev/null
}

if [[ ! -s "$KUBECONFIG" ]]; then
  echo "No kubeconfig for the test cluster at '$KUBECONFIG'"
  write_output "n/a"
fi

if ! kubectl get namespaces --request-timeout=30s > /dev/null 2>&1; then
  echo "Test cluster is not reachable"
  write_output "n/a"
fi

# Upstream Istio and OSSM 3 (what the e2e tests check): deployment istiod in istio-system.
# Sail / OSSM 3 may use another namespace or a revisioned name (istiod-<rev>), so fall back to the app=istiod label.
namespace="istio-system"
istiod=$(kubectl get deployment istiod -n "$namespace" -o name 2> /dev/null | sed 's|.*/||')
if [[ -z "$istiod" ]]; then
  read -r namespace istiod < <(kubectl get deployments -A -l app=istiod \
    -o jsonpath='{range .items[*]}{.metadata.namespace}{" "}{.metadata.name}{"\n"}{end}' 2> /dev/null | head -n 1)
fi

if [[ -z "${istiod:-}" ]]; then
  write_output "none"
fi

echo "Found istiod deployment '$istiod' in namespace '$namespace'"

# Istio version: version label, then helm chart label (istiod-<version>, set by helm and by OSSM 3 / Sail), then image tag.
version=$(deployment_field '{.metadata.labels.app\.kubernetes\.io/version}')
if [[ -z "$version" ]]; then
  chart=$(deployment_field '{.metadata.labels.helm\.sh/chart}')
  [[ "$chart" == istiod-* ]] && version="${chart#istiod-}"
fi
image=$(deployment_field '{.spec.template.spec.containers[0].image}')
if [[ -z "$version" ]]; then
  tag="${image%@*}"
  [[ "$tag" == *:* ]] && version="${tag##*:}"
fi
version="${version:-unknown}"

# Flavor: the managed-by: sail-operator label alone doesn't prove Red Hat (community Sail sets it too),
# the registry.redhat.io image and the servicemeshoperator CSV do.
managed_by=$(deployment_field '{.metadata.labels.app\.kubernetes\.io/managed-by}')
if [[ "$managed_by" != "sail-operator" ]]; then
  write_output "$version"
fi

ossm_version=$(kubectl get csv -A -o jsonpath='{range .items[*]}{.metadata.name}{" "}{.spec.version}{"\n"}{end}' 2> /dev/null |
  awk '$1 ~ /^servicemeshoperator/ {print $2; exit}')
if [[ -n "$ossm_version" ]]; then
  write_output "$version (OSSM $ossm_version)"
elif [[ "$image" == registry.redhat.io/* ]]; then
  write_output "$version (OSSM)"
fi

write_output "$version (Sail)"
