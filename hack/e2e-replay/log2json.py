#!/usr/bin/env python3
"""Convert a recorded GitHub Actions log of `gotestsum --format standard-verbose` into the
JSON lines `gotestsum --jsonfile-timing-events` writes: one pass/fail/skip event per test and package.

Each log line is "<RFC3339 timestamp> <go test output>".
Test results are buffered until the package summary line ("ok|FAIL|?  <pkg>  <elapsed>") names their package.
The summary gotestsum prints after a package (=== Skipped / === Failed) repeats "--- FAIL:" lines,
so result lines are ignored from the package summary line until the next "=== RUN",
and a package summary line identical to the previous one is ignored.

Usage: log2json.py <log file>   (JSON lines are written to stdout)
"""

import json
import re
import sys

RESULT_RE = re.compile(r"^ *--- (PASS|FAIL|SKIP): (\S+) \(([0-9.]+)s\)$")
PACKAGE_RE = re.compile(r"^(ok|FAIL|\?) *\t(\S+/\S+)(?:\t([0-9.]+)s)?")


def event(time, action, package, elapsed, test=None):
    e = {"Time": time, "Action": action, "Package": package}
    if test is not None:
        e["Test"] = test
    e["Elapsed"] = elapsed

    return json.dumps(e, separators=(",", ":"))


def convert(lines):
    pending = []  # (time, action, test, elapsed) of results whose package is not known yet
    in_summary = False
    last_package_line = None

    for raw in lines:
        time, _, line = raw.rstrip("\r\n").lstrip("﻿").partition(" ")

        if line.startswith("=== RUN "):
            in_summary = False

            continue

        result = RESULT_RE.match(line)
        if result:
            if not in_summary:
                action, test, elapsed = result.groups()
                pending.append((time, action.lower(), test, float(elapsed)))

            continue

        package = PACKAGE_RE.match(line)
        if package:
            # When TestMain fails, gotestsum's "=== Failed" summary repeats the whole package output, summary line included.
            if line == last_package_line:
                continue
            last_package_line = line

            status, name, elapsed = package.groups()
            for p_time, p_action, p_test, p_elapsed in pending:
                yield event(p_time, p_action, name, p_elapsed, p_test)
            pending = []

            action = {"ok": "pass", "FAIL": "fail", "?": "skip"}[status]
            yield event(time, action, name, float(elapsed or 0))

            in_summary = True

    # results of a package whose summary line never came (log cut off, runner killed, ...)
    for p_time, p_action, p_test, p_elapsed in pending:
        yield event(p_time, p_action, "", p_elapsed, p_test)


def main():
    with open(sys.argv[1], encoding="utf-8", errors="replace") as log:
        for line in convert(log):
            print(line)


if __name__ == "__main__":
    main()
