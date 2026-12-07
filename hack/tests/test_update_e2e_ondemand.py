"""Golden test of update_e2e_ondemand.py.

Catches a change to the on-demand workflow matrix (or to the script) that was not followed by regenerating the payload.

Run with: python3 hack/tests/test_update_e2e_ondemand.py
"""

import os
import subprocess
import sys
import unittest

REPO_ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..")
SCRIPT = os.path.join("hack", "slack", "update_e2e_ondemand.py")
GOLDEN = os.path.join("hack", "slack", "slack-e2e-ondemand-payload.json")


class UpdateE2EOndemandTest(unittest.TestCase):
    
    def test_payload_matches_golden_file(self):
        result = subprocess.run(
            [sys.executable, SCRIPT], cwd=REPO_ROOT, capture_output=True, text=True, check=False
        )
        self.assertEqual(result.returncode, 0, result.stderr)

        with open(os.path.join(REPO_ROOT, GOLDEN)) as f:
            golden = f.read()

        self.assertEqual(
            result.stdout,
            golden,
            f"{GOLDEN} is out of date, regenerate it with: python3 {SCRIPT} > {GOLDEN}",
        )


if __name__ == "__main__":
    unittest.main()
