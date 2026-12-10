import unittest

from labels import job_key


class JobKeyTests(unittest.TestCase):
    def test_plain_label(self):
        self.assertEqual(job_key("  Alpha  "), "alpha")

    def test_later_colon_is_preserved(self):
        self.assertEqual(job_key("  ALPHA:B  "), "alpha:b")
