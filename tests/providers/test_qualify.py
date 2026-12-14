# SPDX-License-Identifier: Apache-2.0

import unittest

from qualify import verify


def schema(block):
    return {'provider': {'block': {}}, 'resource_schemas': {'test_item': {'block': block}}}


class DriftTest(unittest.TestCase):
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
