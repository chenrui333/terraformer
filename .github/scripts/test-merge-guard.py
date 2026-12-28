# SPDX-License-Identifier: Apache-2.0
"""Decide merges from recorded API shapes, and build merges in a throwaway repository."""

import contextlib
import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest import mock

spec = importlib.util.spec_from_file_location('merge_guard', Path(__file__).with_name('merge-guard.py'))
guard = importlib.util.module_from_spec(spec)
spec.loader.exec_module(guard)

SHA, OTHER, TIP = 'a' * 40, 'b' * 40, 'c' * 40
TESTED, LATER = '1' * 40, '2' * 40
TREE, OLD_TREE = '3' * 40, '4' * 40


def run(name, conclusion='success', created='2026-12-28T10:00:00Z', number=7, base='development-1', tested=TESTED):
    return {'path': f'.github/workflows/{name}', 'conclusion': conclusion, 'status': 'completed' if conclusion else 'queued',
            'display_title': f'#{number} into {base} as {tested}: fix: a title', 'created_at': created,
            'html_url': f'https://example.test/{name}'}


def checks(**options):
    return [run(name, **options) for name in ('test.yml', 'linter.yml', 'govulncheck.yml')]


class API:
    """Pull request 7 is open and green. trees maps each tested merge to its files."""

    def __init__(self, runs=None, integration=()):
        self.runs = checks() if runs is None else runs
        self.pull = {'state': 'open', 'draft': False, 'head': {'sha': SHA}, 'base': {'ref': 'development-1'}}
        self.trees = {TESTED: TREE, LATER: TREE}
        self.integration = [{'display_title': title} for title in integration]
        self.tips = [TIP]

    def __call__(self, path):
        if path == 'pulls/7':
            return self.pull
        if path.startswith('actions/runs?'):
            assert f'head_sha={SHA}' in path and 'event=pull_request' in path
            return {'workflow_runs': self.runs}
        if path.startswith('git/commits/'):
            return {'tree': {'sha': self.trees[path.split('/')[-1]]}}
        if path == 'git/ref/heads/development-1':
            return {'object': {'sha': self.tips.pop(0) if len(self.tips) > 1 else self.tips[0]}}
        assert path.startswith('actions/workflows/test.yml/runs?')
        assert 'branch=development-1' in path and 'status=success' in path and 'event=workflow_dispatch' in path
        return {'workflow_runs': self.integration}


class Check(unittest.TestCase):
    def problems(self, api, reviewed=SHA):
        return '\n'.join(guard.problems(api, 7, reviewed, lambda base, number, sha: TREE))

    def test_reviewed_head_with_green_checks(self):
        self.assertEqual(self.problems(API()), '')

    def test_head_moved_after_the_review(self):
        # Pull request 1350 was merged before its last fixes were reviewed.
        self.assertIn('the review covers', self.problems(API(), OTHER))

    def test_every_check_must_succeed(self):
        for name in ('test.yml', 'cli-regression.yml'):
            for conclusion in ('failure', 'cancelled', 'skipped', None):
                runs = [r for r in checks() if not r['path'].endswith(name)]
                self.assertIn(f'{name} is', self.problems(API([*runs, run(name, conclusion)])))
        self.assertIn('govulncheck.yml did not run', self.problems(API(checks()[:2])))

    def test_only_the_newest_event_counts(self):
        early = checks(conclusion='failure', created='2026-12-28T09:00:00Z', tested=LATER)
        self.assertEqual(self.problems(API([*early, *checks()])), '')
        late = checks(conclusion='failure', created='2026-12-28T11:00:00Z', tested=LATER)
        self.assertIn('test.yml is failure', self.problems(API([*checks(), *late])))
        # A reopened pull request can test the same merge twice. GitHub lists the newest run first.
        self.assertIn('linter.yml is failure', self.problems(
            API([run('linter.yml', 'failure', '2026-12-28T11:00:00Z'), *checks()])))

    def test_other_pull_request_with_the_same_head(self):
        failed = checks(conclusion='failure')
        for other in ({'number': 8}, {'number': 8, 'base': 'main'}, {'base': 'main'}):
            green = checks(created='2026-12-28T11:00:00Z', tested=LATER, **other)
            self.assertIn('test.yml is failure', self.problems(API([*failed, *green])), other)
            self.assertIn('test.yml did not run', self.problems(API(green)), other)

    def test_runs_without_the_tested_commit(self):
        # A title of a pull request can hold anything, but only after the prefix.
        for title in ('fix: a title', f'fix: #7 into development-1 as {TESTED}: x'):
            api = API()
            for r in api.runs:
                r['display_title'] = title
            self.assertIn('did not run', self.problems(api))

    def test_closed_or_draft(self):
        for change in ({'state': 'closed'}, {'draft': True}):
            api = API()
            api.pull |= change
            self.assertIn('not open for a merge', self.problems(api))

    def test_base_changed_the_result(self):
        # Pull requests 1344 and 1345 were both green, but not together.
        # Heads 6, 7 and 8 passed together, but 8 was withdrawn: other files.
        for titles in ((), (f'integration {OLD_TREE}: 6:{OTHER} 7:{SHA} 8:{TIP}',), (f'tests integration {TREE}: 7:{SHA}',)):
            api = API(integration=titles)
            api.trees[TESTED] = OLD_TREE
            self.assertIn('no run tested the files', self.problems(api), titles)
        api = API(integration=(f'integration {TREE}: 6:{OTHER} 7:{SHA}',))
        api.trees[TESTED] = OLD_TREE
        self.assertEqual(self.problems(api), '')
        # The integration has fewer checks, so it cannot replace a failed one.
        api.runs[1]['conclusion'] = 'failure'
        self.assertIn('linter.yml is failure', self.problems(api))


class Merge(unittest.TestCase):
    def merge(self, api, reviewed=SHA):
        calls = []
        guard.merge(api, 7, reviewed, calls.append, lambda base, number, sha: TREE)
        return calls

    def test_merges_only_the_reviewed_head(self):
        [command] = self.merge(API())
        self.assertEqual(command[:4], ['gh', 'pr', 'merge', '7'])
        self.assertEqual(command[-2:], ['--match-head-commit', SHA])

    def test_refuses(self):
        with self.assertRaisesRegex(SystemExit, 'the review covers'):
            self.merge(API(), OTHER)
        api = API()
        api.tips = [TIP, OTHER]
        with self.assertRaisesRegex(SystemExit, 'moved during the check'):
            self.merge(api)


class Combine(unittest.TestCase):
    """The tree of a merge must not depend on how the base got the other change."""

    def setUp(self):
        self.work = tempfile.TemporaryDirectory()
        self.addCleanup(self.work.cleanup)
        clean = {'GIT_CONFIG_GLOBAL': os.devnull, 'GIT_CONFIG_SYSTEM': os.devnull}
        self.enterContext(mock.patch.dict(os.environ, clean))
        origin = os.path.join(self.work.name, 'origin')
        subprocess.check_call(['git', 'init', '--quiet', '-b', 'base', origin])
        self.enterContext(contextlib.chdir(origin))
        self.base = self.commit(None, shared='base')
        self.heads = {1: self.commit(self.base, one='one'), 2: self.commit(self.base, two='two'),
                      3: self.commit(self.base, shared='left'), 4: self.commit(self.base, shared='right')}
        for number, sha in self.heads.items():
            guard.git('update-ref', f'refs/pull/{number}/head', sha)
        guard.git('update-ref', 'refs/heads/base', self.base)
        guard.git('checkout', '--quiet', '--force', 'base')

    def commit(self, parent, **files):
        guard.git('read-tree', *([parent] if parent else ['--empty']))
        for name, text in files.items():
            Path(name).write_text(text)
            guard.git('update-index', '--add', name)
        parents = ['-p', parent] if parent else []
        return guard.git('commit-tree', guard.git('write-tree'), *parents, '-m', 'x')

    def clone(self):
        target = os.path.join(self.work.name, 'clone')
        subprocess.check_call(['git', 'clone', '--quiet', '.', target])
        self.enterContext(contextlib.chdir(target))

    def test_tree_after_a_squash_merge(self):
        _, together = guard.combine(self.base, [self.heads[1], self.heads[2]])
        squash = guard.git('commit-tree', self.heads[1] + '^{tree}', '-p', self.base, '-m', 'squash (#1)')
        self.assertEqual(guard.combine(squash, [self.heads[2]])[1], together)
        self.assertNotEqual(guard.combine(self.base, [self.heads[2]])[1], together)

    def test_conflict(self):
        with self.assertRaisesRegex(SystemExit, 'shared'):
            guard.combine(self.base, [self.heads[3], self.heads[4]])

    def test_apply(self):
        tree = guard.combine(self.base, [self.heads[1], self.heads[2]])[1]
        self.clone()
        guard.apply(tree, [f'{n}:{self.heads[n]}' for n in (1, 2)])
        self.assertEqual(sorted(p.name for p in Path().iterdir() if p.name != '.git'), ['one', 'shared', 'two'])

    def test_apply_rejects_other_heads_or_files(self):
        tree = guard.combine(self.base, [self.heads[1]])[1]
        self.clone()
        for heads, text in (([f'1:{self.heads[2]}'], 'no longer at'), ([f'2:{self.heads[2]}'], 'The branch moved')):
            with self.assertRaisesRegex(SystemExit, text):
                guard.apply(tree, heads)
        self.assertEqual(guard.git('rev-parse', 'HEAD'), self.base)


if __name__ == '__main__':
    unittest.main()
