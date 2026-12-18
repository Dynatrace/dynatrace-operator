#!/usr/bin/env bash

# Detects Istio on the e2e test cluster for the Slack notification, written to $GITHUB_OUTPUT as istio_version:
#   1.27.1 | 1.31.1 (OSSM 3.5.0) | 1.31.1 (Sail) | no istio | n/a
# Never fails the job.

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
if kubectl get deployment istiod -n "$namespace" &> /dev/null; then
  istiod=istiod
else
  read -r namespace istiod < <(kubectl get deployments -A -l app=istiod \
    -o jsonpath='{range .items[*]}{.metadata.namespace}{" "}{.metadata.name}{"\n"}{end}' 2> /dev/null | head -n 1)
fi

if [[ -z "${istiod:-}" ]]; then
  write_output "no istio"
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

# Flavor: a registry.redhat.io image means OSSM. The sail-operator label (app.kubernetes.io/managed-by, or plain
# managed-by on OSSM 3, where app.kubernetes.io/managed-by is Helm) alone doesn't prove Red Hat, community Sail sets it too.
ossm_version=$(kubectl get csv -A -o jsonpath='{range .items[*]}{.metadata.name}{" "}{.spec.version}{"\n"}{end}' 2> /dev/null |
  awk '$1 ~ /^servicemeshoperator/ {print $2; exit}')
if [[ "$image" == registry.redhat.io/* ]]; then
  write_output "$version (OSSM${ossm_version:+ $ossm_version})"
fi

if [[ "$(deployment_field '{.metadata.labels.app\.kubernetes\.io/managed-by}')" == "sail-operator" ||
  "$(deployment_field '{.metadata.labels.managed-by}')" == "sail-operator" ]]; then
  [[ -n "$ossm_version" ]] && write_output "$version (OSSM $ossm_version)"
  write_output "$version (Sail)"
fi

write_output "$version"
