#!/usr/bin/env bash
# Prints the label of an e2e environment, used as its column in the report of hack/e2e/report_grid.py.
# label: <platform> <platform-version> [OLM|FIPS] [PT] [phase3], e.g. "ocp latest OLM PT"

# dont fail if values are not set
PLATFORM="${PLATFORM:-"unknown"}"
PLATFORM_VERSION="${PLATFORM_VERSION:-"unknown"}"
FLC_ENVIRONMENT="${FLC_ENVIRONMENT:-"unknown"}"

label="${PLATFORM:-} ${PLATFORM_VERSION:-}"

# OLM and FIPS are selected from the flc-environment, as in run-e2e-tests.sh
if [[ "$FLC_ENVIRONMENT" =~ "olm" ]]; then
  # skip if the version already says it, e.g. "4-20-olm"
  [[ "$PLATFORM_VERSION" =~ "olm" ]] || label="${label} OLM"
elif [[ "$FLC_ENVIRONMENT" =~ "fips" ]]; then
  [[ "$PLATFORM_VERSION" =~ "fips" ]] || label="${label} FIPS"
fi

if [[ "${USE_PLATFORM_TOKEN:-}" == "true" ]]; then
  label="${label} PT"
fi

if [[ "${USE_TENANT_PHASE3:-}" == "true" ]]; then
  label="${label} phase3"
fi

echo "${label}"
