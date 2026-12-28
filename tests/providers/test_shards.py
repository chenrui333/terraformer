# SPDX-License-Identifier: Apache-2.0
"""Check the functional shards and their final result without plugins."""
import contextlib
import io
from pathlib import Path
import tempfile
import unittest

import functional
import shards

KUBE = '--- PASS: TestKubernetesAndHelmImport (65.95s)'


class PlanTest(unittest.TestCase):
    def cases(self, plan):
        return [sorted(functional.select(shard['cases'].split(','))) for shard in plan]

    def test_full_run_covers_every_case_once(self):
        plan = shards.plan(['all'])
        self.assertEqual(plan, shards.plan(['all']))
        self.assertEqual(len(plan), shards.SHARDS)
        self.assertEqual(len({shard['name'] for shard in plan}), len(plan))
        cases = [case for shard in self.cases(plan) for case in shard]
        self.assertCountEqual(cases, functional.select(['all']))
        self.assertEqual(cases.count('kubernetes'), 1)

    def test_balance(self):
        known = shards.known_seconds()
        loads = [sum(shards.seconds(case, known) for case in shard) for shard in self.cases(shards.plan(['all']))]
        self.assertLess(max(loads) - min(loads), 60)

    def test_small_selections_use_one_runner(self):
        for selectors in (['vultr'], ['aws'], ['helm', 'okta_access'], ['ibm', 'panos', 'google-beta']):
            plan = shards.plan(selectors)
            self.assertEqual([shard['name'] for shard in plan], ['qualify'])
            self.assertCountEqual(self.cases(plan)[0], functional.select(selectors))

    def test_exact_selector(self):
        # github is both a case and the type of github_* cases.
        self.assertGreater(len(functional.select(['github'])), 1)
        self.assertEqual(functional.select(['=github']), ['github'])
        with self.assertRaises(SystemExit):
            functional.select(['=git'])

    def test_unmeasured_case_has_a_weight(self):
        self.assertGreater(shards.seconds('new_case', {'a': 10, 'b': 20, 'c': 90}), 0)


class ResultTest(unittest.TestCase):
    selectors = ['=github', '=okta', 'kubernetes']
    logs = (f'{KUBE}\n    --- PASS: TestKubernetesAndHelmImport/tofu (1.00s)\nPASS\nPASS github {{"a": ["1"]}}\n',
            'STRICT []\nPASS okta {"b": ["2"]}\nSECONDS okta 3.0\n')

    def problems(self, *logs, result='success'):
        with tempfile.TemporaryDirectory() as work:
            for index, text in enumerate(logs):
                (Path(work) / f'functional-{index}').mkdir()
                (Path(work) / f'functional-{index}' / 'functional.log').write_text(text)
            return '\n'.join(shards.problems(self.selectors, result, Path(work)))

    def test_every_case_passed_once(self):
        self.assertEqual(self.problems(*self.logs), '')
        self.assertEqual(self.problems('\n'.join(self.logs)), '')

    def test_incomplete_shards(self):
        for result in ('failure', 'cancelled', 'skipped', ''):
            self.assertIn('did not all succeed', self.problems(*self.logs, result=result))
        self.assertIn('okta: did not finish', self.problems(self.logs[0]))
        self.assertIn('kubernetes: did not finish', self.problems())
        self.assertIn('kubernetes: did not finish',
                      self.problems(self.logs[0].replace('--- PASS: TestKubernetesAndHelmImport (', '--- SKIP: TestKubernetesAndHelmImport ('), self.logs[1]))

    def test_wrong_results(self):
        self.assertIn('okta: passed 2 times', self.problems(*self.logs, self.logs[1]))
        self.assertIn('okta: failed', self.problems(*self.logs, 'FAIL okta wrong identities\n'))
        self.assertIn('kubernetes: failed', self.problems(*self.logs, KUBE.replace('PASS', 'FAIL')))
        self.assertIn('vault: not selected', self.problems(*self.logs, 'PASS vault {}\n'))
        # Provider output that mentions a result is not one.
        self.assertIn('okta: did not finish', self.problems(self.logs[0], 'log: PASS okta {}\n    PASS okta {}\n'))

    def test_times(self):
        self.assertEqual(shards.times([f'{KUBE}\n', self.logs[1]]), {'kubernetes': 66, 'okta': 3})
        slow, usual = 'SECONDS okta 90.0\n', 'SECONDS okta 4.0\n'
        self.assertEqual(shards.times([usual, slow, self.logs[1]]), {'okta': 4})
        with contextlib.redirect_stdout(io.StringIO()) as out:
            functional.report_seconds('okta', 2.96)
        self.assertEqual(out.getvalue(), 'SECONDS okta 3.0\n')


if __name__ == '__main__':
    unittest.main()
