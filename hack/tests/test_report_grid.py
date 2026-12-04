"""Black-box test of report_grid.py.

The script is run as a subprocess on simulated results directories, so nothing of its code is imported
and the expected report is written out in full.

Run with: python3 hack/tests/test_report_grid.py
"""

import json
import os
import subprocess
import sys
import tempfile
import unittest

SCRIPT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "e2e", "report_grid.py")

PACKAGE = "github.com/Dynatrace/dynatrace-operator/test/e2e/scenarios/standard"

OCP = "ocp"
K8S = "k8s"
K8S_PLATFORM_TOKEN = "k8s platform token"
ENVIRONMENTS = [OCP, K8S, K8S_PLATFORM_TOKEN]


# top-level test -> environment -> final action of the test in that environment
SCENARIO = {
    "TestWorkEveryWhere": {OCP: "pass", K8S: "pass", K8S_PLATFORM_TOKEN: "pass"},
    "TestDoNotWorkOCP": {OCP: "fail", K8S: "pass", K8S_PLATFORM_TOKEN: "pass"},
    "TestSkippedOCP": {OCP: "skip", K8S: "pass", K8S_PLATFORM_TOKEN: "pass"},
    "TestWorkOnlyK8SAPIToken": {OCP: "skip", K8S: "pass", K8S_PLATFORM_TOKEN: "fail"},
}

# no test fails anywhere: the report has no grid
SCENARIO_WITHOUT_FAILURE = {
    "TestWorkEveryWhere": {OCP: "pass", K8S: "pass", K8S_PLATFORM_TOKEN: "pass"},
    "TestSkippedOCP": {OCP: "skip", K8S: "pass", K8S_PLATFORM_TOKEN: "pass"},
}

EXPECTED_REPORT = """\
## E2E test results

**4 top-level tests on 3 environments**: :white_check_mark: 8 passed, :x: 2 failed, :fast_forward: 2 skipped.

### Tests that failed somewhere

2 tests failed in at least one environment; the 2 others are not listed.

| Test | k8s | k8s platform token | ocp |
|---|:---:|:---:|:---:|
| `TestDoNotWorkOCP` | :white_check_mark: | :white_check_mark: | :x: |
| `TestWorkOnlyK8SAPIToken` | :white_check_mark: | :x: | :fast_forward: |

:white_check_mark: passed · :x: failed · :fast_forward: skipped · :warning: did not run
"""

# environment.json of "k8s platform token" is missing or malformed: its column is labelled with its directory name
EXPECTED_REPORT_WITH_DIRECTORY_AS_LABEL = EXPECTED_REPORT.replace(
    "| Test | k8s | k8s platform token | ocp |",
    "| Test | k8s | k8s-platform-token | ocp |",
)
assert EXPECTED_REPORT_WITH_DIRECTORY_AS_LABEL != EXPECTED_REPORT

EXPECTED_REPORT_WITHOUT_FAILURE = """\
## E2E test results

**2 top-level tests on 3 environments**: :white_check_mark: 5 passed, :x: 0 failed, :fast_forward: 1 skipped.

No test failed.
"""


def event(action, test=None, elapsed=1.0):
    """One line as written by `gotestsum --jsonfile-timing-events`."""
    e = {"Time": "2026-12-01T15:17:04.271021+01:00", "Action": action, "Package": PACKAGE}
    if test is not None:
        e["Test"] = test
    e["Elapsed"] = elapsed

    return e

def timing_events(scenario, environment):
    """Simulates the timing events of one environment: a subtest and the top-level test for each test, then the package."""
    events = []
    for test, results in scenario.items():
        action = results[environment]
        # gotestsum reports subtests before their parent; they must not be counted as tests
        events.append(event(action, f"{test}/feature/step", elapsed=0.5))
        events.append(event(action, test, elapsed=30))

    package_action = "fail" if any(results[environment] == "fail" for results in scenario.values()) else "pass"
    events.append(event(package_action, elapsed=120))

    return events


def write_environment(root, scenario, environment, metadata):
    """metadata: content of environment.json, None to leave the file out."""
    directory = os.path.join(root, environment.replace(" ", "-"))
    os.makedirs(directory)
    if metadata:
        with open(os.path.join(directory, "environment.json"), "w", encoding="utf-8") as f:
            f.write(metadata)
    with open(os.path.join(directory, "standard.jsonfile-timing-events.log"), "w", encoding="utf-8") as f:
        f.writelines(json.dumps(e) + "\n" for e in timing_events(scenario, environment))

    return directory



def run_report(scenario, metadata=None):
    """metadata: environment -> content of its environment.json (None: no file).
    Environments not listed get a valid environment.json."""
    metadata = metadata or {}
    with tempfile.TemporaryDirectory() as root:
        directories = []
        for env in ENVIRONMENTS:
            env_metadata = metadata[env] if env in metadata else json.dumps({"label": env, "cluster_status": ""})
            directories.append(write_environment(root, scenario, env, env_metadata))

        return subprocess.run([sys.executable, SCRIPT, *directories], capture_output=True, text=True, check=False)


class ReportGridTest(unittest.TestCase):
    maxDiff = None

    def test_report_of_three_environments(self):
        result = run_report(SCENARIO)

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, EXPECTED_REPORT)

    def test_report_without_failed_test(self):
        result = run_report(SCENARIO_WITHOUT_FAILURE)

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, EXPECTED_REPORT_WITHOUT_FAILURE)

    def test_report_with_missing_environment_json(self):
        """ report grid still produced with missing environment.json """
        result = run_report(SCENARIO, metadata={K8S_PLATFORM_TOKEN: None})

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, EXPECTED_REPORT_WITH_DIRECTORY_AS_LABEL)

    def test_report_with_malformed_environment_json(self):
        """ report grid still produced with malformed environment.json """
        for name, metadata in {
            "invalid JSON": '{"label": "k8s platform token", "cluster_',
            "not an object": '["k8s platform token"]',
            "label not a string": '{"label": 42, "cluster_status": ""}',
        }.items():
            with self.subTest(name):
                result = run_report(SCENARIO, metadata={K8S_PLATFORM_TOKEN: metadata})

                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(result.stdout, EXPECTED_REPORT_WITH_DIRECTORY_AS_LABEL)


if __name__ == "__main__":
    unittest.main()
