# SPDX-License-Identifier: Apache-2.0

import copy
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import unittest.mock

import matrix

API = 'untested: the provider asks its API while it plans'
RESULTS = [
    {'type': 'test_a', 'stages': {}, 'variants': [{'check': 'variant', 'path': 'rule', 'detail': 'too many combinations'}]},
    {'type': 'test_b', 'stages': {'planned': API, 'unchanged': API}, 'causes': ['api', 'limit'],
     'findings': [{'check': 'zero', 'path': 'size', 'detail': 'got "secret-looking"'}]},
    {'type': 'test_c', 'stages': {'unchanged': 'update name'}, 'assumed': ['zone'], 'findings': [{'check': 'plan', 'detail': 'update name'}]},
]


def sample(results=RESULTS):
    return {'test': {'primary': matrix.release('1.0.0', '', ['test_a', 'test_b', 'test_c', 'test_d'], results, {'test_a': 'P', 'test_b': 'I'})}}


class MatrixTest(unittest.TestCase):
    def test_rows(self):
        self.assertEqual(sample()['test']['primary']['types'], {
            'test_a': {'untested': 1},
            'test_b': {'refreshed': matrix.NO_CASE, 'planned': API, 'unchanged': API, 'causes': ['api', 'limit'], 'findings': ['zero size']},
            'test_c': {'refreshed': matrix.NO_CASE, 'unchanged': 'update name', 'assumed': ['zone'], 'findings': ['plan: update name']},
            'test_d': {**dict.fromkeys(matrix.STAGES, 'the state check did not finish'), 'refreshed': matrix.NO_CASE, 'causes': ['unfinished']},
        })

    def test_paths_of_empty_values(self):
        variants = [{'path': 'size', 'detail': 'the provider accepts no configuration'}, {'path': 'rule', 'detail': 'too many combinations'}]
        rows = sample([{'type': 'test_a', 'stages': {}, 'variants': variants, 'unkept': ['zone']}])['test']['primary']['types']
        self.assertEqual(rows['test_a'], {'untested': 2, 'refused': ['size'], 'unkept': ['zone']})

    def test_table_counts_each_type_once(self):
        self.assertEqual(list(matrix.table({**sample(), 'other': {}})), [
            '| Provider | Rows | Proven | Assumed | Not planned | `api` | `unfinished` |', '|---|--:|--:|--:|--:|--:|--:|',
            '| `test` | 4 | 1 | 1 | 2 | 1 | 1 |', '| All | 4 | 1 | 1 | 2 | 1 | 1 |'])

    def test_text_does_not_depend_on_the_order(self):
        text = matrix.dump(sample())
        self.assertEqual(text, matrix.dump(sample(RESULTS[::-1])))
        self.assertEqual(json.loads(text), sample())
        self.assertEqual(sum(line.lstrip().startswith('"test_') for line in text.splitlines()), 4)

    def worse(self, change):
        after = copy.deepcopy(sample())
        change(after['test']['primary']['types'])
        return list(matrix.compare(sample(), after))

    def test_regressions(self):
        for change, want in [
            (lambda types: None, []),
            (lambda types: types.update(test_e={'unchanged': 'replace name'}), []),  # New, so nothing got lost.
            (lambda types: types['test_b'].clear(), []),
            (lambda types: types.pop('test_a'), ['test_a: not in the new matrix']),
            (lambda types: types['test_a'].update(unchanged='replace name'), ['test_a: new replacement: replace name']),
            (lambda types: types['test_c'].update(unchanged='replace name', findings=['plan: replace name']),
             ['test_c: new replacement: replace name', 'test_c: new replacement: plan: replace name']),
            (lambda types: types['test_b'].update(findings=['plan size: an empty value: update size', 'zero size']),
             ['test_b: new change: plan size: an empty value: update size']),
            (lambda types: types['test_a'].update(findings=['default path: replace path']), ['test_a: new replacement: default path: replace path']),
            (lambda types: types['test_a'].update(decoded='x', valid='x', planned='x', unchanged='x', findings=['state name']),
             ['test_a: lost "decoded": x', 'test_a: invalid state: state name']),
            (lambda types: types['test_b'].update(planned='the provider refuses to plan', unchanged='the provider refuses to plan'),
             ['test_b: worse "planned": the provider refuses to plan']),
            (lambda types: types['test_a'].update(untested=3), ['test_a: 3 untested variants instead of 1']),
            (lambda types: types['test_a'].update(excluded=1), ['test_a: 1 excluded variants instead of 0']),
            (lambda types: types['test_a'].update(refused=['size'], unkept=['zone']), ['test_a: new refused values: size', 'test_a: new unkept values: zone']),
            (lambda types: types['test_a'].update(assumed=['zone']), ['test_a: planned only with values from the state: zone']),
            (lambda types: types['test_b'].update(assumed=['zone']), []),
            (lambda types: types['test_a'].update(planned=API), [f'test_a: lost "planned": {API}']),
            (lambda types: types['test_a'].update(unchanged='with rule: replace name'), ['test_a: new replacement: with rule: replace name']),
            (lambda types: types['test_a'].update(refreshed=matrix.NO_CASE), [f'test_a: lost "refreshed": {matrix.NO_CASE}']),
        ]:
            with self.subTest(want=want):
                self.assertEqual(self.worse(change), want)

    def test_lost_provider_and_connection(self):
        after = copy.deepcopy(sample())
        after['test']['primary']['connection'] = 'the provider asks its API while it is configured'
        self.assertEqual(list(matrix.compare(sample(), after)), [
            'test primary: lost its connection: the provider asks its API while it is configured'])
        self.assertEqual(list(matrix.compare(sample(), {})), ['test primary: not in the new matrix'])

    def test_summary_counts_a_type_once_and_each_row(self):
        one = sample()['test']['primary']
        both = {'test': {'primary': one, 'legacy': {**one, 'version': '0.9.0'}}, 'test-beta': {'primary': one}}
        text = matrix.summary(both)
        self.assertTrue(text.startswith('8 unique types, 12 matrix rows, 3 provider versions. '), text)
        self.assertIn('9 schema, ', text)
        self.assertIn(' 3 refreshed, ', text)
        self.assertIn(' 3 planned, 3 unchanged. ', text)  # Not test_c, because its zone came from the state.
        self.assertTrue(text.endswith(' 3 untested variants. Not counted: 3 rows that are planned only with values from the state.'), text)

    def test_command(self):
        def run(before, after):
            with tempfile.TemporaryDirectory() as work:
                paths = [Path(work, name) for name in ('before.json', 'after.json')]
                for path, value in zip(paths, (before, after)):
                    path.write_text(matrix.dump(value))
                done = subprocess.run([sys.executable, '-B', matrix.__file__, *paths], capture_output=True, text=True)
                return done.returncode, done.stderr
        better = copy.deepcopy(sample())
        better['test']['primary']['types']['test_c'].clear()
        self.assertEqual(run(sample(), better), (0, ''))
        self.assertEqual(run(better, sample()), (1, f'test_c: lost "refreshed": {matrix.NO_CASE}\n'
                                                    'test_c: lost "unchanged": update name\n'
                                                    'test_c: planned only with values from the state: zone\ntest_c: new change: plan: update name\n'))

    def test_record_of_one_provider(self):
        with tempfile.TemporaryDirectory() as work:
            record, report = Path(work, 'matrix.json'), Path(work, 'report')
            report.mkdir()
            old = {**sample(), 'other': {}}
            record.write_text(matrix.dump(old))
            with unittest.mock.patch.object(matrix, 'RECORD', record):
                self.assertEqual(matrix.stale(sample(), report), [])
                better = copy.deepcopy(sample())
                better['test']['primary']['types']['test_c'].clear()
                self.assertEqual(matrix.stale(better, report), [f'matrix.json: review the changes and replace it with {report}/matrix.json'])
                self.assertEqual(json.loads((report / 'matrix.json').read_text()), {**old, **better})


class CrashTest(unittest.TestCase):
    def test_a_new_crash_behind_another_reason(self):
        old, new = ({'planned': API, 'unchanged': API, 'untested': 2, 'crashes': crashes} for crashes in (['plan'], ['plan', 'plan with rule']))
        self.assertEqual(list(matrix.worse(old, new)), ['new crash: plan with rule'])
        self.assertEqual(list(matrix.worse(new, old)), [])

    def test_crashes_are_recorded(self):
        results = [{'type': 'test_a', 'stages': {}, 'crashes': ['plan with rule']}]
        self.assertEqual(matrix.release('1.0.0', '', ['test_a'], results, {'test_a': 'P'})['types'], {'test_a': {'crashes': ['plan with rule']}})


class SplitTest(unittest.TestCase):
    def test_no_type_is_lost(self):
        pins = json.loads(Path(__file__).with_name('pins.json').read_text())
        for count in (1, 3, 4):
            units = [unit for runner in matrix.split(pins, count) for unit in runner]
            self.assertEqual(len(units), len(set(units)))
            for name in pins:
                parts = sorted((part, parts) for other, part, parts in units if other == name)
                types = [f'{name}_{i}' for i in range(11)]
                self.assertEqual(sorted(kind for part, parts in parts for kind in sorted(types)[part - 1::parts]), sorted(types))


class RecordTest(unittest.TestCase):
    def setUp(self):
        self.record = json.loads(matrix.RECORD.read_text())

    def test_every_gap_has_a_reason(self):
        for name, releases in self.record.items():
            for item in releases.values():
                for kind, row in item['types'].items():
                    with self.subTest(provider=name, type=kind):
                        self.assertEqual('causes' in row, 'planned' in row)
                        self.assertLessEqual(set(row.get('causes', [])), matrix.CAUSES.keys())
                        self.assertNotEqual(row.get('causes'), [])
                    for stage in row.keys() - {'findings', 'untested', 'crashes', 'causes', 'assumed', 'excluded', 'refused', 'unkept'}:
                        with self.subTest(provider=name, type=kind, stage=stage):
                            self.assertIn(stage, matrix.STAGES)
                            self.assertTrue(row[stage].strip())

    def test_pinned_versions(self):
        pins = json.loads(Path(__file__).with_name('pins.json').read_text())
        want = {name: {role: pin['version'] if role == 'primary' else pin[role]['version']
                       for role in ('primary', 'legacy', 'opt_in') if role == 'primary' or role in pin}
                for name, pin in pins.items()}
        self.assertEqual({name: {role: item['version'] for role, item in releases.items()}
                          for name, releases in self.record.items()}, want)

    def test_settings_for_every_provider(self):
        settings = json.loads(Path(__file__).with_name('offline.json').read_text())
        self.assertEqual(settings.keys(), self.record.keys())


if __name__ == '__main__':
    unittest.main()
