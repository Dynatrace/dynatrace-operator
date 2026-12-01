#!/usr/bin/env bash

# Writes the parameters of the e2e tests FLC environment to a json file .

set -eu -o pipefail

# default to the same location as e2e run artifacts
OUTPUT_FILE="${OUTPUT_FILE:-target/results/flc-parameters.json}"

if [[ "${USE_PLATFORM_TOKEN:-}" == "true" ]]; then
  token="platform"
else
  token="api"
fi

if [[ "${USE_TENANT_PHASE3:-}" == "true" ]]; then
  tenant_phase3=true
else
  tenant_phase3=false
fi

mkdir -p "$(dirname "$OUTPUT_FILE")"

# do not fail if a variable was forgotten
cat > "$OUTPUT_FILE" <<EOF
{
  "namespace": "${FLC_NAMESPACE:-}",
  "environment": "${FLC_ENVIRONMENT:-}",
  "platform": "${PLATFORM:-}",
  "version": "${PLATFORM_VERSION:-}",
  "token": "${token}",
  "tenantPhase3": ${tenant_phase3}
}
EOF

echo "Wrote FLC parameters to '$OUTPUT_FILE':"
cat "$OUTPUT_FILE"
