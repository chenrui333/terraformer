# SPDX-License-Identifier: Apache-2.0
"""Check the upgrade suite itself. No binary and no plugin runs here."""
import json
from pathlib import Path
import unittest

import upgrade


def line(case, version, reports, expected=True):
    return 'REPORT ' + json.dumps({'case': case, 'version': version, 'expected': expected, 'reports': reports})


class SuiteTest(unittest.TestCase):
    def test_every_case_is_in_one_scenario(self):
        listed = [key for keys in upgrade.SCENARIOS.values() for key in keys]
        self.assertCountEqual(listed, upgrade.CASES)
        self.assertLessEqual(set(upgrade.QUICK), set(upgrade.CASES))

    def test_every_binary_is_pinned(self):
        pinned = [row.split() for row in upgrade.CHECKSUMS.read_text().splitlines()]
        self.assertTrue(all(len(checksum) == 64 for checksum, _ in pinned))
        # Neither a missing pin nor one that nothing uses any more.
        self.assertCountEqual([file for _, file in pinned], {upgrade.binary(*pair) for pair in upgrade.pairs(upgrade.CASES)})

    def test_pins_of_a_release(self):
        files = {upgrade.binary(*pair).split('/')[1] for pair in upgrade.pairs(upgrade.CASES)}
        manifest = '\n'.join(f'{"a" * 64}  {name}' for name in [*files, 'terraformer-gmail-linux-amd64'])
        lines = upgrade.pins('v9.9.9', manifest, upgrade.CASES)
        self.assertEqual({line.split()[1] for line in lines}, {'v9.9.9/' + name for name in files})
        with self.assertRaisesRegex(SystemExit, 'no checksum for v9.9.9/terraformer-aws-linux-amd64'):
            upgrade.pins('v9.9.9', '', ['aws_glue'])

    def test_a_prepared_release_does_not_run(self):
        waiting = set(upgrade.VERSIONS) - upgrade.PINNED
        self.assertFalse(waiting & {version for _, version in upgrade.pairs(upgrade.CASES)})
        text, _ = upgrade.short_report('', [])
        for version in waiting:
            self.assertIn(f'* {version}', text)

    def test_no_record_without_a_case(self):
        recorded = {(key, version) for version, cases in json.loads(upgrade.EXPECTED.read_text()).items() for key in cases}
        self.assertLessEqual(recorded, set(upgrade.pairs(upgrade.CASES)))

    def test_rows(self):
        report = {'planned': None, 'incomplete_evidence': [{'side': 'new', 'code': 'not-planned', 'count': 2}],
                  'inferred': {'findings': [{'code': 'changed-value', 'effect': 'replace', 'type': 'aws_instance', 'argument': 'disk', 'path': 'disk.size',
                                             'rule': 'forces-replacement', 'resources': 3}]},
                  'unsupported': [{'code': 'form-only', 'type': 'aws_instance', 'argument': 'ami', 'resources': 1}]}
        self.assertEqual(upgrade.summary(report), ['inferred changed-value replace aws_instance disk.size forces-replacement x3',
                                                   'unsupported form-only aws_instance ami x1', 'gap new not-planned x2'])


class ReportTest(unittest.TestCase):
    WANTED = [('opal', 'v0.21.0'), ('vultr', 'v0.22.0')]
    OPAL = {'same': ['inferred changed-address replace opal_message_channel shared-name x2', 'gap new incomplete-import x1'],
            'same, plans': ['planned planned-destroy destroy opal_message_channel still-imported x2', 'planned planned-update none aws_instance state-only x1'],
            'plans of the new state': ['gap old plan-other-state x5']}

    def test_complete_run(self):
        log = '\n'.join(['PASS opal v0.21.0', line('opal', 'v0.21.0', self.OPAL), line('vultr', 'v0.22.0', {'same': [], 'same, plans': []})])
        text, passed = upgrade.short_report(log, self.WANTED)
        self.assertTrue(passed)
        self.assertIn('| Shared names | opal, same | v0.21.0 | destroy 2, none 1 | 1 | 1 | 0 |', text)
        self.assertIn('| No change | vultr, same | v0.22.0 | nothing | 0 | 0 | 0 |', text)
        self.assertIn('* opal from v0.21.0, same: planned-destroy destroy opal_message_channel still-imported x2', text)
        self.assertNotIn('without a result', text)

    def test_a_missing_or_changed_case_is_not_a_pass(self):
        text, passed = upgrade.short_report(line('opal', 'v0.21.0', self.OPAL, expected=False), self.WANTED)
        self.assertFalse(passed)
        self.assertIn('Do not release', text)
        self.assertIn('## Cases without a result\n\n* vultr from v0.22.0', text)
        self.assertIn('## Cases with another report than recorded\n\n* opal from v0.21.0', text)
        self.assertFalse(upgrade.short_report('', [])[1])


class FixtureTest(unittest.TestCase):
    """The fixtures must tell the worlds apart. Only a run can prove that they are complete."""

    def test_kubernetes_manifests(self):
        case = upgrade.CASES['kubernetes_manifests']()

        def get(path, token='synthetic-kubernetes-token'):
            return case['route']('GET', case['hosts'][0], path, {}, {'Authorization': 'Bearer ' + token}, b'')

        root = '/apis/example.test/v1/namespaces/sample/widgets/'
        self.assertEqual([get(root + name)[0] for name in ('demo', 'gone')], [200, 200])
        self.assertEqual(get(root + 'demo')[1]['spec']['size'], 3)
        case['changed'] = True
        self.assertEqual([get(root + name)[0] for name in ('demo', 'gone')], [200, 404])
        self.assertEqual(get(root + 'demo')[1]['spec']['size'], 5)
        self.assertIsNone(get(root + 'other'))
        self.assertIsNone(get('/apis', token='wrong'))

    def test_cloudflare_ends_its_api_between_the_imports(self):
        case = upgrade.CASES['cloudflare_firewall']()
        zone = '/client/v4/zones/' + 'a' * 32
        paths = [zone + '/filters', zone + '/filters/' + '1' * 32]
        access = zone + '/firewall/access_rules/rules/' + '4' * 32

        def get(path):
            return case['route']('GET', case['hosts'][0], path, {}, {'Authorization': 'Bearer ' + case['sensitive'][0]}, b'')

        self.assertTrue(all(get(path)[0] == 200 for path in [*paths, access]))
        case['between']()
        self.assertEqual([get(path) for path in paths], [None] * 2)
        self.assertEqual(get(access)[0], 200)


if __name__ == '__main__':
    unittest.main()
