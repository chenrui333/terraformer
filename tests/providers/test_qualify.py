# SPDX-License-Identifier: Apache-2.0

import importlib
import json
from pathlib import Path
import re
import unittest

from qualify import types_for_version, verify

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


class EvidenceTest(unittest.TestCase):
    def test_plan_claims_have_fixtures(self):
        # A P claim must name a family that a checked-in fixture expects, so
        # every functional run can reproduce it.
        covered = {}
        for path in HERE.glob('*_case.py'):
            plugin = path.stem.removesuffix('_case').split('_')[0]
            covered.setdefault(plugin, set()).update(importlib.import_module(path.stem).case(plugin)['expected'])
        covered['google-beta'] = covered.get('google', set())
        cluster = (HERE.parent / 'kubernetes' / 'import_test.go').read_text()
        covered['kubernetes'] = set(re.findall(r'add\("[a-z]+", "(kubernetes_[a-z0-9_]+)"', cluster))
        covered['helm'] = set(re.findall(r'"(helm_[a-z_]+)"', cluster))
        pins = json.loads((HERE / 'pins.json').read_text())
        missing = [f'{name}: {kind}' for name, pin in pins.items()
                   for kind, level in pin.get('families', {}).items()
                   if level == 'P' and kind not in covered.get(name, ())]
        # Shared type names can have different schemas on the primary pin.
        # Only the named opt-in fixture and its <fixture>_* siblings, which
        # functional.sh runs with that version, prove a plan for it.
        for name, pin in pins.items():
            opt = pin.get('opt_in', {})
            proven = set()
            for path in HERE.glob(opt['fixture'] + '_*case.py') if opt else ():
                proven.update(importlib.import_module(path.stem).case(name)['expected'])
            for kind, level in opt.get('families', {}).items():
                if level == 'P' and kind not in proven:
                    missing.append(f"{name} {opt['version']}: {kind}")
        self.assertEqual(missing, [])
