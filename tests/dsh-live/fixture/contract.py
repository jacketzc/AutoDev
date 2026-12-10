"""Read-only delivery check. Run with python3 -B contract.py."""

import subprocess
import sys
import unittest

from labels import job_key


class JobLabelContract(unittest.TestCase):
    def test_prefix_is_case_insensitive(self):
        self.assertEqual(job_key("  JoB:ALPHA  "), "alpha")

    def test_only_one_prefix_is_removed(self):
        self.assertEqual(job_key(" JOB:JOB:Alpha "), "job:alpha")

    def test_cli(self):
        result = subprocess.run(
            [sys.executable, "-B", "labels.py", "JOB:ALPHA"],
            capture_output=True, text=True, check=True,
        )
        self.assertEqual(result.stdout, "alpha\n")


if __name__ == "__main__":
    suite = unittest.defaultTestLoader.loadTestsFromNames(["test_labels", "__main__"])
    result = unittest.TextTestRunner(verbosity=2).run(suite)
    if result.wasSuccessful():
        print("DSH_LIVE_CONTRACT_OK")
    sys.exit(0 if result.wasSuccessful() else 1)
