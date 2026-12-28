# SPDX-License-Identifier: Apache-2.0
"""Decide merges from recorded API shapes. Nothing is merged or started."""

import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location('merge_guard', Path(__file__).with_name('merge-guard.py'))
guard = importlib.util.module_from_spec(spec)
spec.loader.exec_module(guard)

SHA, OTHER = 'a' * 40, 'b' * 40
BASE, SQUASH = 'c' * 40, 'd' * 40


def run(name, conclusion='success', created='2026-12-28T10:00:00Z'):
    return {'path': f'.github/workflows/{name}', 'conclusion': conclusion, 'status': 'completed' if conclusion else 'queued',
            'created_at': created, 'html_url': f'https://example.test/{name}'}


class API:
    """Pull request 7 is open. The base got the squash merge of 6 when moved is set."""

    def __init__(self, moved=None, title=f'integration of 6:{OTHER[:12]} 7:{SHA[:12]}'):
        self.runs = [run('test.yml'), run('linter.yml'), run('govulncheck.yml')]
        self.pulls = {7: {'state': 'open', 'draft': False, 'head': {'sha': SHA}, 'base': {'ref': 'development-1'}},
                      6: {'merge_commit_sha': SQUASH, 'head': {'sha': OTHER}}}
        self.moved = moved or '2026-12-28T09:00:00Z'
        self.integration = [{'display_title': title, 'head_sha': BASE, 'html_url': 'https://example.test/integration'}]
        self.since = {'status': 'ahead', 'total_commits': 1,
                      'commits': [{'sha': SQUASH, 'commit': {'message': 'fix: six (#6)\n\nbody'}}]}

    def __call__(self, path):
        if path.startswith('pulls/'):
            return self.pulls[int(path.split('/')[1])]
        if path.startswith('actions/runs?'):
            assert f'head_sha={SHA}' in path and 'event=pull_request' in path
            return {'workflow_runs': self.runs}
        if path.startswith('activity?'):
            return [{'after': SQUASH, 'timestamp': self.moved}]
        if path.startswith('actions/workflows/test.yml/runs?'):
            assert 'branch=development-1' in path and 'status=success' in path
            return {'workflow_runs': self.integration}
        assert path == f'compare/{BASE}...{SQUASH}', path
        return self.since


class Check(unittest.TestCase):
    late = '2026-12-28T11:00:00Z'

    def problems(self, api, reviewed=SHA):
        return '\n'.join(guard.problems(api, 7, reviewed))

    def test_reviewed_head_with_green_checks(self):
        self.assertEqual(self.problems(API()), '')

    def test_head_moved_after_the_review(self):
        # Pull request 1350 was merged before its last fixes were reviewed.
        self.assertIn('the review covers', self.problems(API(), OTHER))

    def test_checks(self):
        for conclusion in ('failure', 'cancelled', None):
            api = API()
            api.runs.append(run('cli-regression.yml', conclusion))
            self.assertIn('cli-regression.yml is', self.problems(api))
        api = API()
        api.runs.pop()
        self.assertIn('govulncheck.yml did not run', self.problems(api))
        # Only the last run of a workflow counts.
        api = API()
        api.runs.append(run('test.yml', 'cancelled', '2026-12-28T09:30:00Z'))
        self.assertEqual(self.problems(api), '')
        api.runs.append(run('test.yml', 'failure', '2026-12-28T10:30:00Z'))
        self.assertIn('test.yml is failure', self.problems(api))

    def test_closed_or_draft(self):
        for change in ({'state': 'closed'}, {'draft': True}):
            api = API()
            api.pulls[7] |= change
            self.assertIn('not open for a merge', self.problems(api))

    def test_base_moved(self):
        # Pull requests 1344 and 1345 were both green, but not together.
        api = API(self.late)
        api.integration = []
        self.assertIn('no integration run covers this head', self.problems(api))
        self.assertEqual(self.problems(API(self.late)), '')

    def test_integration_of_other_heads(self):
        for title in (f'integration of 6:{OTHER[:12]}', f'integration of 6:{OTHER[:12]} 7:{OTHER[:12]}',
                      f'integration of 7:{SHA[:12]}', f'integration of 6:{SHA[:12]} 7:{SHA[:12]}', 'tests'):
            self.assertIn('no integration run', self.problems(API(self.late, title)), title)

    def test_base_has_more_than_the_integration(self):
        api = API(self.late)
        api.since['commits'][0]['sha'] = OTHER
        self.assertIn('no integration run', self.problems(api))
        api = API(self.late)
        api.since['commits'].append({'sha': OTHER, 'commit': {'message': "Merge branch 'main'"}})
        api.since['total_commits'] = 2
        self.assertIn('no integration run', self.problems(api))
        for change in ({'status': 'diverged'}, {'total_commits': 300}):
            api = API(self.late)
            api.since |= change
            self.assertIn('no integration run', self.problems(api))


class Start(unittest.TestCase):
    pulls = [{'number': 12, 'draft': False, 'head': {'sha': SHA}}, {'number': 9, 'draft': False, 'head': {'sha': OTHER}},
             {'number': 3, 'draft': True, 'head': {'sha': BASE}}]

    def heads(self, *numbers, pulls=pulls):
        return guard.heads_for(lambda path: pulls, 'development-1', list(numbers))

    def test_heads(self):
        self.assertEqual(self.heads(), f'9:{OTHER[:12]} 12:{SHA[:12]}')
        self.assertEqual(self.heads('3'), f'3:{BASE[:12]}')
        self.assertEqual(guard.HEADS.findall('integration of ' + self.heads()), [('9', OTHER[:12]), ('12', SHA[:12])])

    def test_nothing_to_test(self):
        for numbers, pulls in ((['4'], self.pulls), ([], []), ([], self.pulls[2:])):
            with self.assertRaises(SystemExit):
                self.heads(*numbers, pulls=pulls)


if __name__ == '__main__':
    unittest.main()
