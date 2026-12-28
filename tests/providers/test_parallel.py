# SPDX-License-Identifier: Apache-2.0
"""Check that parallel cases keep their output and their failures."""
import contextlib
import io
import sys
import tempfile
import unittest

import parallel

# "slow" ends only after "fast" ended, so both must run at the same time.
CASE = """
import pathlib, sys, time
work, case = pathlib.Path(sys.argv[1]), sys.argv[2]
print('PASS' if case != 'bad' else 'FAIL', case, flush=True)
while case == 'slow' and not (work / 'fast').exists():
    time.sleep(0.01)
(work / case).touch()
print('SECONDS', case, flush=True)
sys.exit(case == 'bad')
"""


class ParallelTest(unittest.TestCase):
    def run_cases(self, jobs, *cases):
        with tempfile.TemporaryDirectory() as work, contextlib.redirect_stdout(io.StringIO()) as out:
            failed = parallel.run(jobs, cases, [sys.executable, '-c', CASE, work])
        return failed, out.getvalue().splitlines()

    def test_output_stays_together(self):
        self.assertEqual(self.run_cases(2, 'slow', 'fast'),
                         ([], ['PASS fast', 'SECONDS fast', 'PASS slow', 'SECONDS slow']))

    def test_a_failure_does_not_stop_the_others(self):
        failed, lines = self.run_cases(1, 'bad', 'fast')
        self.assertEqual(failed, ['bad'])
        self.assertIn('FAIL bad', lines)
        self.assertIn('PASS fast', lines)

    def test_longest_first(self):
        cases = ['auth0', 'ibm_cis', 'aws_ec2_instance']
        self.assertEqual(parallel.longest_first(cases), ['ibm_cis', 'aws_ec2_instance', 'auth0'])


if __name__ == '__main__':
    unittest.main()
