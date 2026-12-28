# SPDX-License-Identifier: Apache-2.0
"""Accept a commit only with one complete, successful run on main per check."""

import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location('release_evidence', Path(__file__).with_name('release-evidence.py'))
release = importlib.util.module_from_spec(spec)
spec.loader.exec_module(release)

SHA = 'a' * 40


class Evidence(unittest.TestCase):
    def setUp(self):
        self.runs, self.jobs = [], {}
        for index, (_, workflow, jobs, _) in enumerate(release.CHECKS):
            self.runs.append({'id': index, 'path': f'.github/workflows/{workflow}', 'head_sha': SHA, 'head_branch': 'main',
                              'event': 'push', 'conclusion': 'success', 'html_url': f'https://example.test/{index}'})
            self.jobs[index] = [{'name': name, 'conclusion': 'success'} for name in jobs]

    def missing(self):
        def api(path):
            if path.startswith('actions/runs?'):
                return self.runs
            return self.jobs[int(path.split('/')[2])]
        return [index for index, (_, run, _) in enumerate(release.evidence(api, SHA)) if not run]

    def test_complete(self):
        self.assertEqual(self.missing(), [])

    def test_other_runs_do_not_count(self):
        for change in ({'head_sha': 'b' * 40}, {'head_branch': 'development-1'}, {'event': 'pull_request'},
                       {'conclusion': 'failure'}, {'conclusion': None}):
            self.setUp()
            self.runs[0] |= change
            self.assertEqual(self.missing(), [0], change)

    def test_every_job_is_needed(self):
        for index, (_, _, jobs, _) in enumerate(release.CHECKS):
            for position in range(len(jobs)):
                for conclusion in ('skipped', 'cancelled'):
                    self.setUp()
                    self.jobs[index][position]['conclusion'] = conclusion
                    self.assertEqual(self.missing(), [index])

    def test_two_partial_runs_are_not_one(self):
        self.runs.append(self.runs[0] | {'id': 99})
        self.jobs[99] = [self.jobs[0].pop()]
        self.assertEqual(self.missing(), [0])

    def test_some_provider_cases_are_not_all(self):
        index = next(i for i, check in enumerate(release.CHECKS) if check[2] == ['functional result (all)'])
        self.jobs[index][0]['name'] = 'functional result (aws,okta)'
        self.assertEqual(self.missing(), [index])


if __name__ == '__main__':
    unittest.main()
