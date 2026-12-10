#!/usr/bin/env python3
"""Merge the e2e results of several environments into one Markdown report (ICP-964).

Each argument is the results directory of one environment (job), containing:
  - environment.json: {"label": "<column label>", "cluster_status": "<'skipped' or empty>"}
  - *.jsonfile-timing-events.log: JSON lines as written by `gotestsum --jsonfile-timing-events`, one file per make target
A directory that is missing or incomplete (job skipped, artifact not uploaded, ...) still gets a column, without results.
Without a valid environment.json, the column is labelled with the directory name.

The report counts top-level tests only, so the numbers match the test functions in the code.
It contains a headline with the totals and the environments without results,
and a grid of every test that failed somewhere against all environments.

Usage: report_grid.py <results dir>...   (Markdown is written to stdout)
"""

import glob
import json
import os
import sys

PASSED = ":white_check_mark:"
FAILED = ":x:"
SKIPPED = ":fast_forward:"
NOT_RUN = ":warning:"

ACTION_SYMBOL = {"pass": PASSED, "fail": FAILED, "skip": SKIPPED}
# if a test reports several results in the same environment, the worst one wins
PRECEDENCE = {"fail": 3, "pass": 2, "skip": 1}


def read_metadata(path):
    """Content of an environment.json, {} if it is missing or malformed: the environment is then named after its directory."""
    if not os.path.isfile(path):
        return {}
    try:
        with open(path, encoding="utf-8") as f:
            meta = json.load(f)
    except (OSError, ValueError) as e:
        print(f"warning: ignoring malformed {path}: {e}", file=sys.stderr)
        return {}
    if not isinstance(meta, dict):
        print(f"warning: ignoring {path}: not a JSON object", file=sys.stderr)
        return {}

    return meta


class Environment:
    def __init__(self, directory):
        self.name = os.path.basename(os.path.normpath(directory))
        self.cluster_status = ""
        self.tests = {}  # (package, test) -> action, top-level tests only
        self.packages = {}  # package -> action
        self.has_results = False

        meta = read_metadata(os.path.join(directory, "environment.json"))
        if isinstance(meta.get("label"), str) and meta["label"]:
            self.name = meta["label"]
        if isinstance(meta.get("cluster_status"), str):
            self.cluster_status = meta["cluster_status"]

        for results_path in sorted(glob.glob(os.path.join(glob.escape(directory), "*.jsonfile-timing-events.log"))):
            with open(results_path, encoding="utf-8") as f:
                for line in f:
                    if line.strip():
                        self.add(json.loads(line))

    def add(self, event):
        action = event.get("Action")
        if action not in PRECEDENCE:
            return

        package = event.get("Package", "")
        test = event.get("Test")
        if test is None:
            self.packages[package] = action
        elif "/" not in test:
            key = (package, test)
            if PRECEDENCE[action] > PRECEDENCE.get(self.tests.get(key), 0):
                self.tests[key] = action
        self.has_results = True

    def status(self, key):
        package, test = key
        if test is None:
            # pseudo test for a package that failed outside of its tests (e.g. TestMain):
            # it passed wherever the package ran and its failures, if any, came from its tests
            if package not in self.packages:
                action = None
            elif package in self.failed_setup_packages():
                action = "fail"
            else:
                action = "pass"
        else:
            action = self.tests.get(key)

        return ACTION_SYMBOL.get(action, NOT_RUN)

    def failed_setup_packages(self):
        """Packages that failed although none of their top-level tests failed, e.g. because TestMain failed."""
        failed_tests = {package for (package, _), action in self.tests.items() if action == "fail"}

        return {package for package, action in self.packages.items() if action == "fail" and package not in failed_tests}


def short_package(package):
    return package.rsplit("/", 1)[-1] or "unknown package"


def _failed(environments: list[Environment]): 
    failed_tests = sorted({key for env in environments for key, action in env.tests.items() if action == "fail"})
    # include package level failures (eg TestMain failure)
    return failed_tests + sorted({(package, None) for env in environments for package in env.failed_setup_packages()})


def render(environments: list[Environment]):
    environments = sorted(environments, key= lambda j: j.name)
    lines = []

    test_count = len({key for env in environments for key in env.tests})

    failed = _failed(environments)

    passed_runs = sum(action == "pass" for env in environments for action in env.tests.values())
    failed_runs = sum(action == "fail" for env in environments for action in env.tests.values())
    skipped_runs = sum(action == "skip" for env in environments for action in env.tests.values())
    # a package that failed outside of its tests (e.g. TestMain) counts as one failed run
    failed_package_runs = sum(len(env.failed_setup_packages()) for env in environments)
    failed_runs += failed_package_runs

    lines.append("## E2E test results")
    lines.append("")
    lines.append(
        f"**{test_count} top-level tests on {len(environments)} environments**. Total Runs : "
        f"{PASSED} {passed_runs} passed, {FAILED} {failed_runs} failed, {SKIPPED} {skipped_runs} skipped."
    )

    not_deployed = [env.name for env in environments if env.cluster_status == "skipped"]
    no_results = [env.name for env in environments if env.cluster_status != "skipped" and not env.has_results]
    if not_deployed:
        lines.append("")
        lines.append(f"{NOT_RUN} Cluster not deployed: {', '.join(f'`{n}`' for n in not_deployed)}.")
    if no_results:
        lines.append("")
        lines.append(f"{NOT_RUN} No test results: {', '.join(f'`{n}`' for n in no_results)}.")

    lines.append("")
    if not failed:
        lines.append("No test failed.")

        return "\n".join(lines) + "\n"

    lines.append("### Tests that failed somewhere")
    lines.append("")
    lines.append(f"{len(failed)} tests failed in at least one environment.")
    lines.append("")
    lines.append("| Test | " + " | ".join(env.name for env in environments) + " |")
    lines.append("|---|" + ":---:|" * len(environments))
    for key in failed:
        package, test = key
        label = f"`{test}`" if test is not None else f"`{short_package(package)}` (package level)"
        lines.append(f"| {label} | " + " | ".join(env.status(key) for env in environments) + " |")

    lines.append("")
    lines.append(f"{PASSED} passed · {FAILED} failed · {SKIPPED} skipped · {NOT_RUN} did not run")

    return "\n".join(lines) + "\n"


def main():
    if len(sys.argv) < 2:
        sys.exit(__doc__)

    sys.stdout.write(render([Environment(d) for d in sys.argv[1:]]))


if __name__ == "__main__":
    main()