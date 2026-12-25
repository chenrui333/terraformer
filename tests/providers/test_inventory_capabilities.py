# SPDX-License-Identifier: Apache-2.0
import unittest

from inventory_capabilities import COLUMNS, matrix, plan_types


class InventoryCapabilitiesTest(unittest.TestCase):
    def test_independent_evidence(self):
        row = dict(Linked=True, Empty=True, Comparable=True, DriftFields=2, Match=True, Import=False, Move=True)
        full = {'aws_a': row, 'aws_b': dict(row, Linked=False, Match=False, Move=False, DriftFields=0)}
        core = dict(full, aws_a=dict(row, Linked=False))
        gap = {'terraformer_resources': [{'resource': 'aws_a'}, {'resource': 'aws_b'}],
               'docs_resources': [{'resource': 'aws_a'}]}
        rows = matrix(full, core, gap, {'aws_b'})
        self.assertEqual({name for name, flag in zip(COLUMNS, rows['aws_a']) if flag},
                         {'Offline', 'Full', 'Empty', 'Compare', 'Drift fields', 'Match', 'Move proposal', 'Importer'})
        self.assertEqual(rows['aws_a'][COLUMNS.index('Drift fields')], 2)
        self.assertEqual({name for name, flag in zip(COLUMNS, rows['aws_b']) if flag},
                         {'Offline', 'Empty', 'Compare', 'Plan fixture'})

    def test_profiles_cannot_disagree_on_field_coverage(self):
        row = dict(Linked=True, Empty=True, Comparable=True, DriftFields=2, Match=False, Import=False, Move=False)
        gap = {'terraformer_resources': [{'resource': 'aws_b'}], 'docs_resources': [{'resource': 'aws_b'}]}
        with self.assertRaisesRegex(ValueError, 'inconsistent profile evidence: aws_a'):
            matrix({'aws_a': row}, {'aws_a': dict(row, DriftFields=1)}, gap, set())

    def test_plan_claim_cannot_borrow_opt_in_fixture(self):
        pin = {'version': '1', 'families': {'aws_sqs_queue': 'P'},
               'opt_in': {'fixture': 'aws', 'version': '2'}}
        with self.assertRaisesRegex(ValueError, 'aws_sqs_queue'):
            plan_types(pin)
