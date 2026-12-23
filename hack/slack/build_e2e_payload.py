#!/usr/bin/env python3
"""Build the Slack message (Block Kit payload) of an e2e workflow run.

The rows come from the matrix of the run, so the message follows the matrix: there is no payload file to keep in sync.

  --environments  the matrix entries, as JSON: a list or {"include": [...]}.
                  Each entry has a "platform" and an "flc-environment", which is the key of its result.
  --results       the outputs of the matrix jobs, as collected by hoverkraft-tech/ci-github-common/actions/get-matrix-outputs:
                  a JSON array of objects {"<flc-environment>": {"label": ..., "cluster_status": ..., "istio_version": ..., "outcome": ..., "job_id": ...}}.
                  An environment without a result (job cancelled, runner lost, ...) still gets a row.
  --title         first line of the message (mrkdwn)
  --run-url       URL of the workflow run, e.g. https://github.com/<owner>/<repo>/actions/runs/<run id>: the links point into it
  --run-number    number of the workflow run, shown in the link to its logs
  --report-grid-job-id  check run id of the job that wrote the test report grid in the run summary

The table has three columns (environment, istio, result) per platform, in the order of the matrix.
The istio column is the version found on the cluster by .github/scripts/detect-istio.sh: "<version>", "none" or "n/a".

Usage: build_e2e_payload.py --title <title> --run-url <url> --run-number <n> --environments <json> --results <json> [--report-grid-job-id <id>]
(the payload is written to stdout)
"""

import argparse
import json
import sys
from itertools import zip_longest

SUCCESS = "white_check_mark"
FAILURE = "red_circle"
SKIPPED = "large_yellow_circle"
NO_RESULT = "warning"


def parse_environments(raw):
    environments = json.loads(raw) if raw else []
    if isinstance(environments, dict):
        environments = environments.get("include", [])
    return environments


def parse_results(raw):
    """Merge the outputs of the matrix jobs into {flc-environment: result}. Unusable values are ignored."""
    try:
        outputs = json.loads(raw) if raw else []
    except ValueError as e:
        print(f"warning: ignoring malformed results: {e} while parsing {raw}", file=sys.stderr)
        return {}
    if not isinstance(outputs, list):
        outputs = [outputs]

    results = {}
    for output in outputs:
        if isinstance(output, dict):
            results.update({key: value for key, value in output.items() if isinstance(value, dict)})
    return results


def emoji(result):
    if result is None:
        return NO_RESULT
    if "skipped" in (result.get("cluster_status"), result.get("outcome")):
        return SKIPPED
    if result.get("outcome") == "success":
        return SUCCESS
    return FAILURE


def cell(*elements):
    return {"type": "rich_text", "elements": [{"type": "rich_text_section", "elements": list(elements)}]}


def text(value, bold=False):
    element = {"type": "text", "text": value}
    if bold:
        element["style"] = {"bold": True}
    return element


def link(url, value):
    return {"type": "link", "url": url, "text": value}


class Run:
    def __init__(self, url, number):
        self.url = url.rstrip("/")
        self.number = number

    def job_url(self, job_id):
        return f"{self.url}/job/{job_id}" if job_id else self.url

    def summary_url(self, job_id):
        return f"{self.url}#summary-{job_id}" if job_id else self.url


def environment_cells(environment, results, run):
    key = environment.get("flc-environment", "")
    result = results.get(key)
    label = (result or {}).get("label") or key
    istio = (result or {}).get("istio_version") or "n/a"
    return [
        cell(text(label)),
        cell(text(istio)),
        cell(link(run.job_url((result or {}).get("job_id")), "tests "), {"type": "emoji", "name": emoji(result)}),
    ]


def table(environments, results, run):
    platforms = {}  # platform -> its environments, in the order of the matrix
    for environment in environments:
        platforms.setdefault(environment.get("platform", ""), []).append(environment)

    header = []
    for _ in platforms:
        header += [cell(text("environment")), cell({"type": "emoji", "name": "istio"}), cell(text("result", bold=True))]

    rows = [header]
    # the platforms have a different number of environments: fill the shorter columns
    for line in zip_longest(*platforms.values()):
        row = []
        for environment in line:
            if environment is None:
                row += [cell(text("n/a")), cell(text("n/a")), cell(text("n/a"))]
            else:
                row += environment_cells(environment, results, run)
        rows.append(row)

    return {"type": "table", "rows": rows}


def build_payload(title, run, environments, results, report_grid_job_id):
    return {
        "blocks": [
            {"type": "section", "text": {"type": "mrkdwn", "text": title}},
            cell(link(run.summary_url(report_grid_job_id), "test report grid")),
            table(environments, results, run),
            cell(link(run.url, f"detailed logs of run #{run.number}")),
        ]
    }


def main():
    parser = argparse.ArgumentParser(description="Build the Slack message of an e2e workflow run.")
    parser.add_argument("--title", required=True)
    parser.add_argument("--run-url", required=True)
    parser.add_argument("--run-number", required=True)
    parser.add_argument("--environments", required=True)
    parser.add_argument("--results", default="")
    parser.add_argument("--report-grid-job-id", default="")
    args = parser.parse_args()

    payload = build_payload(
        args.title,
        Run(args.run_url, args.run_number),
        parse_environments(args.environments),
        parse_results(args.results),
        args.report_grid_job_id,
    )
    print(json.dumps(payload, indent=2))


if __name__ == "__main__":
    main()
