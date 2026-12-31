"""Black-box test of build_e2e_payload.py.

The script is run as a subprocess, like the e2e workflows do, and the table of the payload is compared cell by cell.

Run with: python3 hack/tests/test_build_e2e_payload.py
"""

import json
import os
import subprocess
import sys
import unittest

SCRIPT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "slack", "build_e2e_payload.py")

RUN_URL = "https://github.com/Dynatrace/dynatrace-operator/actions/runs/42"

ENVIRONMENTS = [
    {"platform": "k8s", "version": "latest", "flc-environment": "dto-k8s-latest-flc"},
    {"platform": "k8s", "version": "latest", "flc-environment": "dto-k8s-latest-pt-flc", "token": "platform"},
    {"platform": "ocp", "version": "latest", "flc-environment": "dto-ocp-latest-flc"},
    {"platform": "ocp", "version": "latest", "flc-environment": "dto-ocp-olm-flc"},
    {"platform": "ocp", "version": "latest", "flc-environment": "dto-ocp-fips"},
]

# as returned by get-matrix-outputs: one object per matrix job; dto-ocp-fips has no result
RESULTS = [
    {"dto-k8s-latest-flc": {"label": "k8s latest", "cluster_status": "success", "istio_version": "1.28.0", "outcome": "success", "job_id": "1"}},
    {"dto-k8s-latest-pt-flc": {"label": "k8s latest PT", "cluster_status": "skipped", "istio_version": "n/a", "outcome": "failure", "job_id": "2"}},
    {"dto-ocp-latest-flc": {"label": "ocp latest", "cluster_status": "success", "istio_version": "none", "outcome": "failure", "job_id": "3"}},
    {"dto-ocp-olm-flc": {"label": "ocp latest OLM", "cluster_status": "", "outcome": "skipped", "job_id": "4"}},
]

HEADER = ["environment", ":istio:", "*result*", "environment", ":istio:", "*result*"]


def run_script(*args):
    result = subprocess.run(
        [sys.executable, SCRIPT, *args],
        capture_output=True,
        text=True,
        check=False,
    )
    return result


def build(environments=ENVIRONMENTS, results=RESULTS, report_grid_job_id="99"):
    args = ["--title", "E2E daily test results", "--run-url", RUN_URL, "--run-number", "7",
            "--environments", json.dumps(environments)]
    if results is not None:
        args += ["--results", results if isinstance(results, str) else json.dumps(results)]
    if report_grid_job_id is not None:
        args += ["--report-grid-job-id", report_grid_job_id]
    result = run_script(*args)
    if result.returncode != 0:
        raise AssertionError(result.stderr)
    return json.loads(result.stdout)


def render(element):
    """One element of a cell as short text: "*bold*", "[text](url)", ":emoji:"."""
    if element["type"] == "link":
        return f"[{element['text']}]({element['url']})"
    if element["type"] == "emoji":
        return f":{element['name']}:"
    if element.get("style", {}).get("bold"):
        return f"*{element['text']}*"
    return element["text"]


def render_cell(cell):
    return "".join(render(element) for section in cell["elements"] for element in section["elements"])


def render_table(payload):
    tables = [block for block in payload["blocks"] if block["type"] == "table"]
    return [[render_cell(cell) for cell in row] for row in tables[0]["rows"]]


class BuildE2EPayloadTest(unittest.TestCase):
    def test_table_has_three_columns_per_platform(self):
        self.assertEqual(
            render_table(build()),
            [
                HEADER,
                ["k8s latest", "1.28.0", f"[tests ]({RUN_URL}/job/1):white_check_mark:",
                 "ocp latest", "none", f"[tests ]({RUN_URL}/job/3):red_circle:"],
                ["k8s latest PT", "n/a", f"[tests ]({RUN_URL}/job/2):large_yellow_circle:",
                 # no istio_version in the result
                 "ocp latest OLM", "n/a", f"[tests ]({RUN_URL}/job/4):large_yellow_circle:"],
                ["n/a", "n/a", "n/a",
                 "dto-ocp-fips", "n/a", f"[tests ]({RUN_URL}):warning:"],
            ],
        )

    def test_blocks_are_title_report_grid_table_and_logs(self):
        blocks = build()["blocks"]

        self.assertEqual([block["type"] for block in blocks], ["section", "rich_text", "table", "rich_text"])
        self.assertEqual(blocks[0]["text"], {"type": "mrkdwn", "text": "E2E daily test results"})
        self.assertEqual(render_cell(blocks[1]), f"[test report grid]({RUN_URL}#summary-99)")
        self.assertEqual(render_cell(blocks[3]), f"[detailed logs of run #7]({RUN_URL})")

    def test_report_grid_links_to_the_run_without_job_id(self):
        blocks = build(report_grid_job_id="")["blocks"]

        self.assertEqual(render_cell(blocks[1]), f"[test report grid]({RUN_URL})")

    def test_matrix_include_object_is_accepted(self):
        self.assertEqual(render_table(build(environments={"include": ENVIRONMENTS})), render_table(build()))

    def test_every_environment_has_a_row_without_results(self):
        for results in (None, "", "not json"):
            with self.subTest(results=results):
                self.assertEqual(
                    render_table(build(environments=ENVIRONMENTS[:3], results=results)),
                    [
                        HEADER,
                        ["dto-k8s-latest-flc", "n/a", f"[tests ]({RUN_URL}):warning:",
                         "dto-ocp-latest-flc", "n/a", f"[tests ]({RUN_URL}):warning:"],
                        ["dto-k8s-latest-pt-flc", "n/a", f"[tests ]({RUN_URL}):warning:", "n/a", "n/a", "n/a"],
                    ],
                )

    def test_single_platform_has_three_columns(self):
        table = render_table(build(environments=ENVIRONMENTS[:2]))

        self.assertEqual(table[0], ["environment", ":istio:", "*result*"])
        self.assertEqual(len(table), 3)


if __name__ == "__main__":
    unittest.main()
