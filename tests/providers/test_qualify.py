# SPDX-License-Identifier: Apache-2.0

import json
from pathlib import Path
import re
import unittest

import functional
from qualify import DECISIONS, decision_errors, sensitive_arguments, state_errors, types_for_version, verify, version_for_case

HERE = Path(__file__).parent


def schema(block):
    return {'provider': {'block': {}}, 'resource_schemas': {'test_item': {'block': block}}}


class DriftTest(unittest.TestCase):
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


class SensitiveDecisionTest(unittest.TestCase):
    def test_new_and_stale_arguments(self):
        secret = {'type': 'string', 'optional': True, 'sensitive': True}
        block = {'attributes': {
            'password': secret, 'name': {'type': 'string', 'required': True},
            'token': {'type': 'string', 'computed': True, 'sensitive': True},
            'password_wo': {**secret, 'write_only': True},
            'login': {'optional': True, 'nested_type': {'nesting_mode': 'map', 'attributes': {'key': secret}}},
        }, 'block_types': {'server': {'nesting_mode': 'list', 'block': {'attributes': {'key': secret}}}}}
        required = set(sensitive_arguments(schema(block), ['test_item', 'test_missing']))
        self.assertEqual(required, {'test_item.password', 'test_item.login.key', 'test_item.server.key'})
        paths = {'password': 'cleared', 'login.key': 'unread', 'server.key': 'skipped'}
        table = {'marked': {'test': {'test_item': paths}}, 'unmarked': {}}
        for name in ('test', 'test-beta'):  # google-beta shares the google decisions
            self.assertEqual(list(decision_errors(table, name, required)), [])
        del paths['server.key']
        paths['old'] = 'unread'
        errors = list(decision_errors(table, 'test', required))
        self.assertEqual(len(errors), 2)
        self.assertIn('test_item.server.key: sensitive argument without a decision', errors[0])
        self.assertIn('test_item.old: decision for an argument', errors[1])
        self.assertEqual(len(list(decision_errors(table, 'other', required))), 3)

    def test_argument_that_a_provider_starts_to_mark(self):
        table = {'marked': {'test': {'test_item': {'key': 'to-fix'}}}, 'unmarked': {'test': {'test_item': {'key': 'to-fix'}}}}
        errors = list(decision_errors(table, 'test', {'test_item.key'}))
        self.assertEqual(len(errors), 1)
        self.assertIn('test_item.key: now marked', errors[0])

    def test_recorded_decisions(self):
        table = json.loads(DECISIONS.read_text())
        providers = json.loads((HERE / 'pins.json').read_text())
        guide = (HERE.parent.parent / 'docs' / 'provider-architecture.md').read_text()
        for group in ('marked', 'unmarked'):
            self.assertLessEqual(set(table[group]), set(providers))
            for types in table[group].values():
                for kind, paths in types.items():
                    for path, decision in paths.items():
                        self.assertIn(f'| `{decision}` |', guide, f'{kind}.{path}: undocumented decision')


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
