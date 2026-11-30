#!/usr/bin/env bash
# Prints the recorded log of an E2E job and reproduces its outcome.
# Expects JOB_NAME to be the job name as shown in GitHub Actions.
set -euo pipefail

FILENAME=$(echo "$JOB_NAME" | tr -d '(),' | tr ' ' '_' | tr '[:upper:]' '[:lower:]')
FULL_PATH=hack/e2e-replay/$FILENAME.log

if [[ ! -f "$FULL_PATH" ]]; then
  echo "::error::No replay file found for job '$JOB_NAME' (expected $FULL_PATH)"
  exit 1
fi

cat "$FULL_PATH"

# Same output the run-e2e action sets, as recorded in the log ("skipped" or empty).
CLUSTER_STATUS=$(grep -a -o -m1 'Cluster status: [a-z]*' "$FULL_PATH" | sed 's/Cluster status: //' || true)
echo "cluster_status=$CLUSTER_STATUS" >> "$GITHUB_OUTPUT"

# Test results as `gotestsum --jsonfile-timing-events` would have written them: one JSON event per line.
# Written before failing below, so following `if: always()` steps can still report on them.
# RESULTS_DIR is meant to be uploaded as an artifact for report.py; E2E_ENVIRONMENT is its column label there.
RESULTS_DIR=${RESULTS_DIR:-e2e-results}
mkdir -p "$RESULTS_DIR"
python3 "$(dirname "$0")/log2json.py" "$FULL_PATH" > "$RESULTS_DIR/gotestsum.json"
python3 -c 'import json, sys; print(json.dumps({"environment": sys.argv[1], "job_name": sys.argv[2], "cluster_status": sys.argv[3]}))' \
  "${E2E_ENVIRONMENT:-$JOB_NAME}" "$JOB_NAME" "$CLUSTER_STATUS" > "$RESULTS_DIR/environment.json"

DELIMITER="GOTESTSUM_JSON_$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')"
{
  echo "gotestsum_json<<$DELIMITER"
  cat "$RESULTS_DIR/gotestsum.json"
  echo "$DELIMITER"
} >> "$GITHUB_OUTPUT"

if [[ "$CLUSTER_STATUS" == "skipped" ]] || grep -a -q '##\[error\]' "$FULL_PATH"; then
  echo "::error::Recorded run of '$JOB_NAME' failed"
  exit 1
fi
