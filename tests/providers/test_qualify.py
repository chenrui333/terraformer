# SPDX-License-Identifier: Apache-2.0

import json
from pathlib import Path
import re
import unittest

import functional
from qualify import types_for_version, verify, version_for_case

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
