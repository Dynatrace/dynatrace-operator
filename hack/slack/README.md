## Slack message of the e2e workflows

The `notify-slack` job of [e2e-tests.yaml](../../.github/workflows/e2e-tests.yaml) and [e2e-tests-ondemand.yaml](../../.github/workflows/e2e-tests-ondemand.yaml)
builds its message with [build_e2e_payload.py](build_e2e_payload.py), from:

- the matrix entries of the run (`--environments`): one table row per entry, three columns (environment, istio, result) per platform
- the outputs of the matrix jobs (`--results`), as collected by `get-matrix-outputs`:
  `{"<flc-environment>": {"label": ..., "cluster_status": ..., "istio_version": ..., "outcome": ..., "job_id": ...}}`

An environment without an output (job cancelled, runner lost, ...) is shown with :warning:.

The script needs python3 only, its tests are in [hack/tests/test_build_e2e_payload.py](../tests/test_build_e2e_payload.py) (`make test/python`).

### Build a payload locally

```bash
python3 hack/slack/build_e2e_payload.py \
  --title "E2E daily test results for \`main\`" \
  --run-url https://github.com/Dynatrace/dynatrace-operator/actions/runs/1 \
  --run-number 1 \
  --environments '[{"platform": "k8s", "flc-environment": "dto-k8s-latest-flc"}, {"platform": "ocp", "flc-environment": "dto-ocp-latest-flc"}]' \
  --results '[{"dto-k8s-latest-flc": {"label": "k8s latest", "cluster_status": "success", "istio_version": "1.28.0", "outcome": "success", "job_id": "1"}}]' \
  > slack-e2e-payload.json
```

### How to validate payloads using Slack's Block Kit Builder

Open [Block Kit Builder](https://app.slack.com/block-kit-builder/)
and paste the content of `slack-e2e-payload.json` into the left panel
