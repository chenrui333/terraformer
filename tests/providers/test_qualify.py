# SPDX-License-Identifier: Apache-2.0

import json
from pathlib import Path
import re
import tempfile
import unittest
from unittest import mock

import functional
import matrix
import qualify
from qualify import (ARNS, DEFAULTS, REPLACEMENTS, arn_errors, arn_lists, claims_for, condition_errors, dump_defaults, dump_replacements, find_defaults, find_replacements, newest_patch, read_decisions, read_defaults, read_replacements,
                     decision_errors, sensitive_paths, state_errors, types_for_version, verify, version_for_case)

HERE = Path(__file__).parent


def schema(block):
    return {'provider': {'block': {}}, 'resource_schemas': {'test_item': {'block': block}}}


class DriftTest(unittest.TestCase):
    def test_decision_about_a_default(self):
        decisions = {'test_a': {'default name': 'refused later', 'default gone': 'refused later'}}
        results = [{'type': 'test_a', 'defaults': ['name']}]
        self.assertEqual(list(state_errors(decisions, ['test_a'], results)), ['test_a: default gone: decision in state.json without a finding'])

    def test_no_exception_replaces_an_object(self):
        # Without the empty value, the next plan changes the argument to its default.
        replaced = {(kind, path) for kind, versions in read_replacements(REPLACEMENTS).items() for changes in versions.values() for path in changes.get('changed', [])}
        decisions = json.loads(qualify.STATE_DECISIONS.read_text())
        excepted = {(kind, key.removeprefix('default ')) for types in decisions.values() for kind, keys in types.items() for key in keys if key.startswith('default ')}
        self.assertEqual(sorted(excepted & replaced), [])
        record = json.loads(qualify.DEFAULTS.parents[1].joinpath('tests/providers/empty_values.json').read_text())
        self.assertEqual([(kind, path) for kind, paths in record['types'].items() for path, reason in paths.items()
                          if (kind, path) in replaced and reason != 'replaces the object'], [])

    def test_no_exception_opens_something(self):
        # Without the empty value, the next plan has the default, such as ACTIVE or ANYWHERE.
        names = re.compile(r'(^|[._])(status|state|enabled|active|public|access|permissions?|connection|scheme|usage|ssl_required|scope|switch)$')

        def opening(types):
            return [(kind, key) for kind, keys in types.items() for key in keys
                    if key.startswith('default ') and names.search(key.removeprefix('default '))]

        # An argument at the top level comes right after the prefix.
        self.assertEqual(opening({'test_a': {'default status': '', 'default rule.access': '', 'default statuses': '', 'invalid status': ''}}),
                         [('test_a', 'default status'), ('test_a', 'default rule.access')])
        decisions = json.loads(qualify.STATE_DECISIONS.read_text())
        self.assertEqual([found for types in decisions.values() for found in opening(types)], [])

    def test_each_default_was_reviewed(self):
        # An import writes these empty values, so a later update must not fail because of one.
        table = qualify.read_defaults(qualify.DEFAULTS)
        record = json.loads(qualify.DEFAULTS.parents[1].joinpath('tests/providers/empty_values.json').read_text())
        used = {(kind, path) for kind, versions in table.items() for paths in versions.values() for path in paths}
        reviewed = {(kind, path): reason for kind, paths in record['types'].items() for path, reason in paths.items()}
        self.assertEqual(sorted(used ^ set(reviewed)), [])
        self.assertEqual(sorted(set(reviewed.values()) - set(record['reasons'])), [])

    def test_shared_schema_required_on_both_versions(self):
        pin = {'opt_in': {'version': '2', 'shared_types': ['test_group']}}
        inventory = {'test_group': '1', 'test_old': '1', 'test_new': '2'}
        for version, exclusive in [('1', 'test_old'), ('2', 'test_new')]:
            with self.subTest(version=version):
                types = types_for_version(pin, inventory, version)
                managed = {exclusive: {'block': {}}}
                published = {'resource_schemas': managed}
                self.assertEqual(list(verify(published, types)), ['test_group: missing managed schema'])
                managed['test_group'] = {'block': {}}
                self.assertEqual(list(verify(published, types)), [])

    def test_removed_management(self):
        for block in ({'data_source_schemas': {'test_item': {'block': {}}}},
                      {'resource_schemas': {'test_item': {'block': None}}}):
            self.assertEqual(list(verify(block, ['test_item'])), ['test_item: missing managed schema'])

    def test_upgrade(self):
        old = schema({'attributes': {'label': {'type': 'string', 'optional': True},
                                     'status': {'type': 'string', 'computed': True}},
                      'block_types': {'filter': {'nesting_mode': 'list', 'block': {
                          'attributes': {'level': {'type': 'number', 'optional': True}}}}}})
        new = schema({'attributes': {'label': {'type': 'string', 'computed': True},
                                     'new_field': {'optional': True}},
                      'block_types': {'filter': {'nesting_mode': 'list', 'min_items': 1, 'block': {
                          'attributes': {'level': {'type': 'string', 'required': True}}}}}})
        new['provider']['block'] = {'attributes': {'account': {'required': True}}}
        self.assertCountEqual(list(verify(new, ['test_item'], old)), [
            'provider.account: new required input', 'test_item.label: no longer configurable',
            'test_item.filter: new required input', 'test_item.filter.level: changed type or nesting',
            'test_item.filter.level: new required input'])
        self.assertEqual(list(verify(old, ['test_item'], old)), [])


class ARNTest(unittest.TestCase):
    def test_lists_come_from_the_schema(self):
        def attribute(**flags):
            return {'block': {'attributes': {'arn': {'type': 'string', **flags}}}}
        schema = {'resource_schemas': {'aws_topic': attribute(computed=True), 'aws_topic_policy': attribute(required=True), 'aws_target': attribute(required=True),
                                       'aws_vpc': attribute(computed=True), 'aws_stream': attribute(optional=True, computed=True), 'aws_eip': {'block': {}}},
                  'resource_identity_schemas': {'aws_topic': {'attributes': {'arn': {}}}, 'aws_topic_policy': {'attributes': {'arn': {}}},
                                                'aws_target': {'attributes': {'rule': {}, 'target_id': {}}}}}
        types = schema['resource_schemas']
        # A policy of a topic has no other identity than the topic.
        want = {'argument': ['aws_target'], 'identity': ['aws_topic', 'aws_topic_policy']}
        self.assertEqual(arn_lists(schema, types), want)
        self.assertEqual(list(arn_errors(want, schema, types)), [])
        self.assertEqual(list(arn_errors({'argument': [], 'identity': [*want['identity'], 'aws_vpc']}, schema, types)), [
            'aws_target: arns.json lacks it in "argument", but the provider schema says otherwise',
            'aws_vpc: arns.json has it in "identity", but the provider schema says otherwise'])

    def test_no_type_is_in_both_lists(self):
        recorded = json.loads(ARNS.read_text())
        self.assertFalse(set(recorded['argument']) & set(recorded['identity']))


class StateDecisionTest(unittest.TestCase):
    def test_new_stale_and_missing_results(self):
        table = {'test_a': {'config wait': 'no import sets it', 'zero size': 'fixed since'},
                 '*': {'crash plan': 'needs a configured client', 'untested service': 'gone'}}
        results = [{'type': 'test_a', 'findings': [{'check': 'config', 'path': 'wait', 'detail': 'Unsupported argument'},
                                                   {'check': 'zero', 'path': 'ttl', 'detail': 'expected ttl to be at least 1'}]},
                   {'type': 'test_b', 'findings': [{'check': 'state', 'detail': 'cannot read it'}, {'check': 'crash', 'path': 'plan', 'detail': 'EOF'}]},
                   {'type': 'test_c', 'untested': [{'check': 'untested', 'path': 'configuration', 'detail': 'the plugin stopped'}],
                    'findings': [{'check': 'crash', 'path': 'validate', 'detail': 'the plugin stopped'}]}]
        self.assertEqual(list(state_errors(table, ['test_a', 'test_b', 'test_c', 'test_d'], results)), [
            'test_d: the state check did not finish', 'test_a: zero ttl: expected ttl to be at least 1',
            'test_b: state: cannot read it', 'test_c: crash validate: the plugin stopped',
            'test_c: untested configuration: the plugin stopped', 'test_a: zero size: decision in state.json without a finding',
            '*: untested service: decision in state.json without a finding'])


class DefaultsTest(unittest.TestCase):
    def test_agreement(self):
        def result(kind, *paths):
            return {'type': kind, 'defaults': list(paths)}
        reports = [('google', '8.1.0', [result('google_a', 'name', 'ttl'), {'type': 'google_b'}]),
                   ('google-beta', '8.1.0', [result('google_a', 'ttl', 'size')]),
                   ('openstack', '1.5.0', [result('openstack_a', 'name')]), ('openstack', '3.5.0', [result('openstack_a', 'name', 'zone')]),
                   ('vultr', '2.1.0', [result('vultr_a', 'name', 'zone')]), ('vultr', '2.1.0', [result('vultr_a', 'zone')])]  # A later patch.
        decisions = {'openstack': {'openstack_a': {'default zone': 'the API refuses it'}}}
        self.assertEqual(find_defaults(reports, decisions), {
            'google_a': {'8.1.0': ['name', 'size', 'ttl']}, 'openstack_a': {'1.5.0': ['name'], '3.5.0': ['name']}, 'vultr_a': {'2.1.0': ['zone']}})

    def test_newest_patch(self):
        releases = ['1.2.3', '1.2.10', '1.2.11-rc1', '1.20.4', '1.3.0', '2.0.0']
        self.assertEqual(newest_patch(releases, '1.2.3'), '1.2.10')
        self.assertIsNone(newest_patch(releases, '1.2.10'))

    def test_recorded_defaults(self):
        pins = json.loads((HERE / 'pins.json').read_text())
        pinned = {pin[key]['version'] if key else pin['version'] for pin in pins.values() for key in ('', 'legacy', 'opt_in') if not key or key in pin}
        table, replaced = read_defaults(DEFAULTS), read_replacements(REPLACEMENTS)
        for directory, files in ((DEFAULTS, dump_defaults(table)), (REPLACEMENTS, dump_replacements(replaced))):
            self.assertEqual({file.name: file.read_text() for file in directory.glob('*.go') if not file.name.startswith('table')}, files)
        for versions in (*table.values(), *replaced.values()):
            self.assertLessEqual(set(versions), pinned)

    def test_replacements(self):
        def result(kind, changed, removed=()):
            return {'type': kind, 'replaces': {'changed': list(changed), 'removed': list(removed)}}
        reports = [('google', '8.1.0', [result('google_a', ['zone', 'name'], ['zone']), {'type': 'google_b', 'replaces': {}}]),
                   ('google-beta', '8.1.0', [result('google_a', ['name'], ['zone'])]),  # Only what both say.
                   ('vultr', '2.1.0', [result('vultr_a', ['region'])]), ('vultr', '2.1.0', [result('vultr_a', [])])]  # A later patch.
        self.assertEqual(find_replacements(reports), {'google_a': {'8.1.0': {'changed': ['name'], 'removed': ['zone']}}})

    def test_replacement_files(self):
        table = {'google_a': {'8.1.0': {'changed': ['a.b.name', 'a.zone', 'name'], 'removed': ['a.b.name', 'note']}, '7.2.0': {'removed': ['note']}},
                 'google_a_b': {'8.1.0': {'changed': ['name']}}, 'azurerm_a': {'5.0.0': {'changed': ['name']}}}
        files = dump_replacements(table)
        self.assertEqual(sorted(files), ['azurerm.go', 'google.go'])
        self.assertIn('//go:build !tfm_select || tfm_azure\n', files['azurerm.go'])
        self.assertIn('`8.1.0\na@7.2.0 -note\na a.b.name- a.zone name,-note\na_b name`', files['google.go'])
        with tempfile.TemporaryDirectory() as work:
            for name, text in files.items():
                Path(work, name).write_text(text)
            self.assertEqual(read_replacements(Path(work)), table)

    def test_default_files(self):
        table = {'google_a': {'8.1.0': ['a.zone', 'name'], '7.2.0': ['name']}, 'google_b': {'8.1.0': ['ttl']}, 'azurerm_a': {'5.0.0': ['name']}}
        files = dump_defaults(table)
        self.assertEqual(sorted(files), ['azurerm.go', 'google.go'])
        self.assertIn('//go:build !tfm_select || tfm_azure\n', files['azurerm.go'])
        self.assertIn('package argumentdefaults\n', files['azurerm.go'])
        self.assertIn('`8.1.0\na@7.2.0 name\na a.zone name\nb ttl`', files['google.go'])
        with tempfile.TemporaryDirectory() as work:
            for name, text in files.items():
                Path(work, name).write_text(text)
            self.assertEqual(read_defaults(Path(work)), table)

    def test_every_file_belongs_to_a_build(self):
        for file in [*DEFAULTS.glob('*.go'), *REPLACEMENTS.glob('*.go')]:
            if tag := re.match(r'//go:build !tfm_select \|\| tfm_(\w+)\n', file.read_text()):
                self.assertTrue((HERE.parents[1] / f'cmd/provider_cmd_{tag[1]}.go').exists(), file.name)


class JudgeTest(unittest.TestCase):
    PINS = {'test': {'version': '2.0.0', 'legacy': {'version': '1.0.0', 'types': ['test_old']}}}
    INVENTORY = {'test': {'test_a': '2.0.0', 'test_b': '2.0.0', 'test_old': '1.0.0'}}

    def reports(self, directory, **files):
        for file, (version, kinds) in files.items():
            types = [{'type': kind, 'stages': {}, 'defaults': ['name'] if kind == 'test_a' else None} for kind in kinds]
            (directory / f'test-{file}.json').write_text(json.dumps({'provider': 'test', 'version': version, 'connection': '', 'types': types,
                                                                           'later': None, 'exit': 0}))

    def judge(self, *changes, extra=None, replaced=None, pins=PINS, inventory=INVENTORY, **files):
        with tempfile.TemporaryDirectory() as work:
            directory, defaults, replacements = Path(work, 'report'), Path(work, 'defaults'), Path(work, 'replacements')
            directory.mkdir()
            replacements.mkdir()
            defaults.mkdir()
            for name, text in dump_replacements(replaced or {}).items():
                (replacements / name).write_text(text)
            self.reports(directory, **files)
            for file, change in changes:
                file = directory / f'test-{file}.json'
                file.write_text(json.dumps(json.loads(file.read_text()) | change))
            for name, text in dump_defaults({'test_a': {'2.0.0': ['name']}, 'test_b': {'2.0.0': ['gone']}, **(extra or {})}).items():
                (defaults / name).write_text(text)
            with (mock.patch.object(qualify, 'DEFAULTS', defaults), mock.patch.object(qualify, 'REPLACEMENTS', replacements),
                  mock.patch.object(matrix, 'stale', return_value=[]), mock.patch('builtins.print')):
                return list(qualify.judge(pins, inventory, {}, ['test'], directory))

    def test_every_type_once(self):
        stale = "defaults: test_b: has {'2.0.0': ['gone']}, but the plugins need None"
        self.assertEqual(self.judge(old=('1.0.0', ['test_old']), one=('2.0.0', ['test_a']), two=('2.0.0', ['test_b'])), [stale])
        self.assertEqual(self.judge(old=('1.0.0', ['test_old']), one=('2.0.0', ['test_a'])),
                         ['test 2.0.0: test_b: no result', 'test: test_b: the state check did not finish', stale])
        self.assertEqual(self.judge(old=('1.0.0', ['test_old']), one=('2.0.0', ['test_a', 'test_b']), two=('2.0.0', ['test_b'])),
                         ['test 2.0.0: test_b: 2 results', stale])

    def test_defaults_of_a_type_that_another_provider_has(self):
        pins, inventory = {**self.PINS, 'test-beta': {'version': '2.0.0'}}, {**self.INVENTORY, 'test-beta': {'test_a': '2.0.0'}}
        files = {'old': ('1.0.0', ['test_old']), 'new': ('2.0.0', ['test_a', 'test_b'])}
        # Only test-beta needs the zone, and this run does not have it.
        extra = {'test_a': {'2.0.0': ['name', 'zone']}, 'test_b': {}}
        errors = self.judge(extra=extra, pins=pins, inventory=inventory, **files)
        self.assertFalse([error for error in errors if 'test_a' in error], errors)
        missing = self.judge(extra={**extra, 'test_a': {'2.0.0': ['zone']}}, pins=pins, inventory=inventory, **files)
        self.assertIn("defaults: test_a: has {'2.0.0': ['zone']}, but the plugins need {'2.0.0': ['name', 'zone']}", missing)
        self.assertTrue([error for error in self.judge(extra=extra, **files) if 'test_a' in error])

    def test_a_later_patch_needs_evidence(self):
        files = {'old': ('1.0.0', ['test_old']), 'new': ('2.0.0', ['test_a', 'test_b']), 'later': ('2.0.1', ['test_a'])}
        asked = ('new', {'later': '2.0.1'})
        stale = "defaults: test_b: has {'2.0.0': ['gone']}, but the plugins need None"
        self.assertEqual(self.judge(asked, **files), [stale])
        broken = {'types': [], 'exit': 125}
        errors = self.judge(asked, ('later', broken), **files)
        self.assertEqual(errors[:2], ['test 2.0.1: the state check ended with status 125', 'test 2.0.1: test_a: no result'])
        self.assertEqual(self.judge(**files), ['test 2.0.1: nothing asked for this report', stale])
        crash = {'types': [{'type': 'test_a', 'stages': {}, 'defaults': ['name'], 'crashes': ['plan with rule']}]}
        self.assertEqual(self.judge(asked, ('later', crash), **files), ['test 2.0.1: test_a: new crash: plan with rule', stale])
        del files['later']
        self.assertIn('test 2.0.1: test_a: no result', self.judge(asked, **files))

    def test_runners_have_to_ask_the_same_patch(self):
        parts = ({'provider': 'test', 'version': '2.0.0', 'connection': '', 'exit': 0, 'later': later,
                  'types': [{'type': kind, 'stages': {}, 'defaults': ['name']}]} for kind, later in (('test_a', '2.0.1'), ('test_b', None)))
        files = {'one': ('2.0.0', []), 'two': ('2.0.0', []), 'old': ('1.0.0', ['test_old']), 'later': ('2.0.1', ['test_a'])}
        errors = self.judge(*zip(('one', 'two'), parts), **files)
        self.assertIn('test 2.0.0: the runners saw different newest patches: 2.0.1, none; run the check again', errors)

    def test_a_result_that_nothing_asked_for(self):
        old = ('1.0.0', ['test_old'])
        errors = self.judge(old=old, one=('2.0.0', ['test_a', 'test_b']), two=('2.0.0', ['test_b']))
        self.assertEqual(errors[0], 'test 2.0.0: test_b: 2 results')
        errors = self.judge(old=old, one=('2.0.0', ['test_a', 'test_b', 'test_typo']))
        self.assertEqual(errors[0], 'test 2.0.0: test_typo: 1 result, but nothing asked for it')

    def test_replacements_come_from_the_plugins(self):
        found = {'types': [{'type': kind, 'stages': {}, 'defaults': ['name'] if kind == 'test_a' else None, 'replaces': {'changed': ['zone']} if kind == 'test_b' else {}}
                           for kind in ('test_a', 'test_b')]}
        self.assertIn("replacements: test_b: has None, but the plugins need {'2.0.0': {'changed': ['zone']}}",
                      self.judge(('one', found), old=('1.0.0', ['test_old']), one=('2.0.0', ['test_a', 'test_b'])))

    def test_replacements_of_a_type_that_another_provider_has(self):
        pins, inventory = {**self.PINS, 'test-beta': {'version': '2.0.0'}}, {**self.INVENTORY, 'test-beta': {'test_a': '2.0.0'}}
        files = {'old': ('1.0.0', ['test_old']), 'new': ('2.0.0', ['test_a', 'test_b'])}

        def errors(*changed, recorded=('zone',), **options):
            types = [{'type': 'test_a', 'stages': {}, 'defaults': ['name'], 'replaces': {'changed': list(changed)}}, {'type': 'test_b', 'stages': {}}]
            found = self.judge(('new', {'types': types}), replaced={'test_a': {'2.0.0': {'changed': list(recorded)}}}, **options, **files)
            return [error for error in found if error.startswith('replacements')]

        both = {'pins': pins, 'inventory': inventory}
        # Only this provider replaces the object for the name, so both do not agree on it.
        self.assertEqual(errors('name', 'zone', **both), [])
        self.assertTrue(errors('name', 'zone'))
        self.assertEqual(errors('name', recorded=('name', 'zone'), **both),
                         ["replacements: test_a: has {'2.0.0': {'changed': ['name', 'zone']}}, but the plugins need {'2.0.0': {'changed': ['name']}}"])
        self.assertTrue(errors(**both))

    def test_a_full_run_drops_types_without_evidence(self):
        self.assertIn("defaults: test_gone: has {'2.0.0': ['name']}, but the plugins need None",
                      self.judge(extra={'test_gone': {'2.0.0': ['name']}}, one=('2.0.0', ['test_a', 'test_b']), old=('1.0.0', ['test_old'])))

    def test_candidate_against_the_primary_pin(self):
        with tempfile.TemporaryDirectory() as work:
            directory = Path(work)
            self.reports(directory, **{'1.0.0': ('1.0.0', ['test_old']), '2.0.0': ('2.0.0', ['test_a', 'test_b'])})
            (directory / 'candidate').mkdir()
            self.reports(directory / 'candidate', **{'3.0.0': ('3.0.0', ['test_a', 'test_b'])})

            def compare():
                return list(qualify.compare_candidate('test', self.PINS['test'], self.INVENTORY['test'], {}, directory, '3.0.0'))

            self.assertEqual(compare(), [])
            file = directory / 'candidate' / 'test-3.0.0.json'
            report = json.loads(file.read_text())
            report['types'][0]['untested'] = [{'check': 'untested', 'path': 'combinations', 'detail': 'too many'}]
            file.write_text(json.dumps(report))
            self.assertEqual(compare(), ['test_a: untested combinations: too many'])

    def test_claims_belong_to_the_assigned_version(self):
        pin = json.loads((HERE / 'pins.json').read_text())['panos']
        primary, opt_in = (claims_for(pin, version) for version in (pin['version'], pin['opt_in']['version']))
        self.assertEqual((primary.get('panos_address'), opt_in.get('panos_address')), (None, 'P'))
        self.assertEqual((primary.get('panos_telemetry'), opt_in.get('panos_telemetry')), ('P', None))


class SensitiveDecisionTest(unittest.TestCase):
    def test_new_and_stale_attributes(self):
        secret = {'type': 'string', 'optional': True, 'sensitive': True}
        computed = {'type': 'string', 'computed': True, 'sensitive': True}
        block = {'attributes': {
            'password': secret, 'name': {'type': 'string', 'required': True}, 'token': computed,
            'password_wo': {**secret, 'write_only': True}, 'variables': {'type': ['map', 'string'], 'optional': True},
            'login': {'optional': True, 'nested_type': {'nesting_mode': 'map', 'attributes': {'key': secret, 'hash': computed}}},
        }, 'block_types': {'server': {'nesting_mode': 'list', 'block': {'attributes': {'key': secret}}}}}
        source = schema(block)
        required = set(sensitive_paths(source, ['test_item', 'test_missing']))
        self.assertEqual(required, {
            ('marked', 'test_item.password'), ('marked', 'test_item.login.*.key'), ('marked', 'test_item.server.key'),
            ('computed', 'test_item.token'), ('computed', 'test_item.login.*.hash')})
        paths = {'password': 'cleared', 'login.*.key': 'unread', 'server.key': 'skipped'}
        state = {'token': 'cleared', 'login.*.hash': 'not-secret'}
        table = {'marked': {'test': {'test_item': paths}}, 'computed': {'test': {'test_item': state}},
                 'unmarked': {'test': {'test_item': {'variables.KEY': 'checked', 'server': 'checked'}}}}
        for name in ('test', 'test-beta'):  # google-beta shares the google decisions
            self.assertEqual(list(decision_errors(table, name, required, [source])), [])
        del paths['server.key'], state['token']
        paths['old'] = 'unread'
        paths['token'] = 'unread'  # became computed
        table['unmarked']['test']['test_item'] = {'server.typo': 'cleared', 'login.user': 'cleared'}
        self.assertEqual(list(decision_errors(table, 'test', required, [source])), [
            'test_item.server.key: sensitive marked attribute without a decision in sensitive.txt',
            'test_item.old: "marked" decision for an attribute that is no longer sensitive or supported',
            'test_item.token: "marked" decision for an attribute that is no longer sensitive or supported',
            'test_item.token: sensitive computed attribute without a decision in sensitive.txt',
            'test_item.login.user: decision for an attribute that no longer exists',
            'test_item.server.typo: decision for an attribute that no longer exists'])
        self.assertEqual(len(list(decision_errors(table, 'other', required, [source]))), 5)

    def test_arguments_of_conditions(self):
        source = schema({'attributes': {
            'type': {'type': 'string', 'optional': True}, 'login': {'type': ['list', ['object', {'user': 'string'}]], 'optional': True},
            'headers': {'type': ['map', 'string'], 'optional': True},
        }, 'block_types': {'action': {'nesting_mode': 'list', 'block': {'attributes': {'type': {'type': 'string', 'required': True}}}}}})
        conditions = {'test_item': ['type', 'login.user', 'headers.X-Key', 'action.type'], 'test_other': ['typo']}
        self.assertEqual(list(condition_errors(conditions, ['test_item'], [source])), [])
        conditions['test_item'] = ['login.name', 'action.kind', 'types']
        self.assertEqual([error.split(':')[0] for error in condition_errors(conditions, ['test_item'], [source])],
                         ['test_item.login.name', 'test_item.action.kind', 'test_item.types'])

    def test_attribute_that_a_provider_starts_to_mark(self):
        source = schema({'attributes': {'key': {'type': 'string', 'computed': True, 'sensitive': True}}})
        table = {'marked': {}, 'computed': {}, 'unmarked': {'test': {'test_item': {'key': 'cleared'}}}}
        self.assertEqual(list(decision_errors(table, 'test', set(sensitive_paths(source, ['test_item'])), [source])), [
            'test_item.key: now marked by the provider; move its decision to "computed"'])

    def test_recorded_decisions(self):
        table = read_decisions()
        providers = json.loads((HERE / 'pins.json').read_text())
        guide = (HERE.parent.parent / 'docs' / 'provider-architecture.md').read_text()
        self.assertEqual(set(table), {'marked', 'computed', 'unmarked'})
        for group in table:
            self.assertLessEqual(set(table[group]), set(providers))
            for types in table[group].values():
                for kind, paths in types.items():
                    for path, decision in paths.items():
                        self.assertIn(f'| `{decision}` |', guide, f'{kind}.{path}: undocumented decision')

    def test_guide_counts_the_tested_types(self):
        guide = (HERE.parent.parent / 'docs' / 'provider-architecture.md').read_text()
        table = guide.partition('### Reviewed releases')[2].partition('\n## ')[0]
        rows = {}
        for line in table.splitlines():
            cells = [cell.strip() for cell in line.strip('|').split('|')]
            if len(cells) == 5 and cells[0].startswith('`'):
                rows[cells[0].strip('`')] = (cells[2], int(cells[3]), re.findall(r'(\d+) types with', cells[4]))
        providers = json.loads((HERE / 'pins.json').read_text())
        self.assertEqual(rows, {name: (pin['version'], sum(claim == 'P' for claim in pin.get('families', {}).values()),
                                       [str(len(pin['opt_in']['types']))] if 'opt_in' in pin else [])
                                for name, pin in providers.items()})

    def test_cleared_values_plan_no_change(self):
        table = read_decisions()
        providers = json.loads((HERE / 'pins.json').read_text())
        proven = {kind for pin in providers.values() for claims in (pin, pin.get('opt_in', {}))
                  for kind, claim in claims.get('families', {}).items() if claim == 'P'}
        cleared = {kind for types in table.values() for kinds in types.values()
                   for kind, paths in kinds.items() if 'cleared' in paths.values()}
        self.assertEqual(cleared - proven, UNPLANNED, 'add a functional fixture for each new cleared decision')


# These were cleared before each new "cleared" decision needed a fixture.
UNPLANNED = {
    'azurerm_cosmosdb_account', 'azurerm_data_factory_integration_runtime_self_hosted', 'azurerm_eventhub_namespace',
    'azurerm_eventhub_namespace_authorization_rule', 'azurerm_purview_account', 'azurerm_windows_web_app',
    'ibm_cd_toolchain_tool_jenkins'}


def fixture_evidence(pins):
    """Map each provider version to the types its selected cases plan."""
    covered = {}
    for name in functional.select(['all']):
        if name == 'kubernetes':
            cluster = (HERE.parent / 'kubernetes' / 'import_test.go').read_text()
            covered['kubernetes', pins['kubernetes']['version']] = set(
                re.findall(r'add\("[a-z]+", "(kubernetes_[a-z0-9_]+)"', cluster))
            covered['helm', pins['helm']['version']] = set(re.findall(r'"(helm_[a-z_]+)"', cluster))
            continue
        plugin = name.split('_')[0]
        covered.setdefault((plugin, version_for_case(pins[plugin], name)), set()).update(functional.fixture(name)['expected'])
    return covered


def unproven(pins, covered):
    # Shared type names can have different schemas in the opt-in version, so
    # each claim needs a fixture that ran against that exact version.
    missing = []
    for name, pin in pins.items():
        opt = pin.get('opt_in', {})
        for claims in (pin, opt):
            for kind, level in claims.get('families', {}).items():
                # The primary version has no schema for an exclusive opt-in type.
                version = opt['version'] if kind in opt.get('types', ()) else claims['version']
                if level == 'P' and kind not in covered.get((name, version), ()):
                    missing.append(f'{name} {version}: {kind}')
    return missing


class EvidenceTest(unittest.TestCase):
    def setUp(self):
        self.pins = json.loads((HERE / 'pins.json').read_text())
        self.covered = fixture_evidence(self.pins)

    def test_plan_claims_have_fixtures(self):
        self.assertEqual(unproven(self.pins, self.covered), [])

    def test_planned_fixtures_are_claimed(self):
        # An unclaimed fixture could be removed without anyone noticing.
        unclaimed = []
        for (name, version), kinds in self.covered.items():
            pin = self.pins[name]
            claims = {**pin.get('opt_in', {}).get('families', {}), **pin.get('families', {})}
            unclaimed += [f'{name} {version}: {kind}' for kind in sorted(kinds) if claims.get(kind) != 'P']
        self.assertEqual(unclaimed, [])

    def test_claims_cannot_borrow_another_plugin_or_version(self):
        self.pins['google-beta']['families']['google_sql_database_instance'] = 'P'
        self.pins['panos'].setdefault('families', {})['panos_address_group'] = 'P'
        self.assertEqual(unproven(self.pins, self.covered), [
            f"google-beta {self.pins['google-beta']['version']}: google_sql_database_instance",
            f"panos {self.pins['panos']['version']}: panos_address_group"])


class SelectionTest(unittest.TestCase):
    def test_selectors(self):
        everything = functional.select(['all'])
        self.assertLessEqual({'google-beta', 'kubernetes', 'vault', 'vault_auth'}, set(everything))
        vault = sorted(path.stem.removesuffix('_case') for path in HERE.glob('vault_*_case.py'))
        self.assertEqual(functional.select(['vault_auth', 'vault']),
                         ['vault_auth', 'vault', *(case for case in vault if case != 'vault_auth')])
        self.assertEqual(functional.select(['google-beta']), ['google-beta'])
        self.assertEqual(functional.select(['helm', 'kubernetes']), ['kubernetes'])
        self.assertNotIn('google-beta', functional.select(['google']))
        with self.assertRaises(SystemExit):
            functional.select(['unknown'])
