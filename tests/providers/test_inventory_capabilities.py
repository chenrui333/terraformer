# SPDX-License-Identifier: Apache-2.0
import unittest

from inventory_capabilities import COLUMNS, matrix, plan_types


class InventoryCapabilitiesTest(unittest.TestCase):
    def test_independent_evidence(self):
        row = dict(Linked=True, Comparable=True, Match=True, Import=False, Move=True)
        full = {'aws_a': row, 'aws_b': dict(row, Linked=False, Match=False, Move=False)}
        core = dict(full, aws_a=dict(row, Linked=False))
        gap = {'terraformer_resources': [{'resource': 'aws_a'}, {'resource': 'aws_b'}],
               'docs_resources': [{'resource': 'aws_a'}]}
        rows = matrix(full, core, gap, {'aws_b'})
        self.assertEqual({name for name, flag in zip(COLUMNS, rows['aws_a']) if flag},
                         {'Offline', 'Full', 'Compare', 'Match', 'Move proposal', 'Importer'})
        self.assertEqual({name for name, flag in zip(COLUMNS, rows['aws_b']) if flag},
                         {'Offline', 'Compare', 'Plan fixture'})

    def test_plan_claim_cannot_borrow_opt_in_fixture(self):
        pin = {'version': '1', 'families': {'aws_sqs_queue': 'P'},
               'opt_in': {'fixture': 'aws', 'version': '2'}}
        with self.assertRaisesRegex(ValueError, 'aws_sqs_queue'):
            plan_types(pin)
