# SPDX-License-Identifier: Apache-2.0
"""Accept a commit only with one complete, successful run on main per check."""

import contextlib
import importlib.util
import io
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

spec = importlib.util.spec_from_file_location('release_evidence', Path(__file__).with_name('release-evidence.py'))
release = importlib.util.module_from_spec(spec)
spec.loader.exec_module(release)

SHA = 'a' * 40


class Evidence(unittest.TestCase):
    def setUp(self):
        self.runs, self.jobs = [], {}
        for index, (_, workflow, jobs, _, step) in enumerate(release.CHECKS):
            self.runs.append({'id': index, 'path': f'.github/workflows/{workflow}', 'head_sha': SHA, 'head_branch': 'main',
                              'event': 'push', 'conclusion': 'success', 'html_url': f'https://example.test/{index}'})
            self.jobs[index] = [{'name': name, 'conclusion': 'success', 'steps': [
                {'name': 'checkout', 'conclusion': 'success'}, {'name': step, 'conclusion': 'success'}]} for name in jobs]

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
        for index, (_, _, jobs, _, _) in enumerate(release.CHECKS):
            for position in range(len(jobs)):
                for conclusion in ('skipped', 'cancelled'):
                    self.setUp()
                    self.jobs[index][position]['conclusion'] = conclusion
                    self.assertEqual(self.missing(), [index])

    def test_native_snapshot_without_the_review_binaries(self):
        # Their steps are skipped, but the jobs still succeed.
        index = next(i for i, check in enumerate(release.CHECKS) if check[1] == 'release.yaml')
        for position in range(6):
            self.setUp()
            self.jobs[index][position]['steps'][1]['conclusion'] = 'skipped'
            self.assertEqual(self.missing(), [index])

    def test_only_a_recovery_of_an_old_commit_is_exempt(self):
        def git(*args):
            return subprocess.check_output(['git', *args], text=True).strip()

        clean = {f'GIT_{role}_{key}': 't' for role in ('AUTHOR', 'COMMITTER') for key in ('NAME', 'EMAIL')}
        clean |= {'GIT_CONFIG_GLOBAL': os.devnull, 'GIT_CONFIG_SYSTEM': os.devnull}
        with tempfile.TemporaryDirectory() as work, contextlib.chdir(work), mock.patch.dict(os.environ, clean):
            git('init', '--quiet')
            commits = []
            for tag in ('v0.21.0', 'v0.22.0', 'v0.21.1'):  # the last one is new, whatever its number says
                git('commit', '--quiet', '--allow-empty', '-m', tag)
                git('tag', tag)
                commits.append(git('rev-parse', 'HEAD'))
            with mock.patch.object(release, 'LAST_WITHOUT', commits[1]):
                self.assertEqual([release.exempt(commit) for commit in commits], [True, True, False])
                for args, checked in ((['--recover', 'v0.21.0'], False), (['--recover', 'v0.22.0'], False),
                                      (['--recover', 'v0.21.1'], True), (['v0.21.0'], True), (['v0.21.1'], True)):
                    with (mock.patch.object(sys, 'argv', ['release-evidence.py', *args]),
                          mock.patch.object(release, 'evidence', return_value=[]) as evidence,
                          contextlib.redirect_stdout(io.StringIO())):
                        release.main()
                    self.assertEqual(evidence.called, checked, args)
            with self.assertRaises(subprocess.CalledProcessError):  # an unknown commit is an error, not an answer
                release.exempt(commits[0])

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
