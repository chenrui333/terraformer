# SPDX-License-Identifier: Apache-2.0
import unittest

from inventory_capabilities import COLUMNS, check_proposals, matrix, plan_types, proposal_types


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

    def test_invalid_probe_evidence_cannot_count_as_coverage(self):
        row = dict(Linked=True, Empty=True, Comparable=True, Match=False, Import=False, Move=False)
        gap = {'terraformer_resources': [{'resource': 'aws_a'}], 'docs_resources': [{'resource': 'aws_a'}]}
        for invalid in ({}, {'DriftFields': True}, {'DriftFields': -1}, {'DriftFields': '2'},
                        {'DriftFields': 1, 'Comparable': False}, {'DriftFields': 0, 'Empty': False}):
            with self.subTest(invalid=invalid):
                profile = {'aws_a': {**row, **invalid}}
                with self.assertRaisesRegex(ValueError, '(invalid field coverage|incomplete comparison probes): aws_a'):
                    matrix(profile, profile, gap, set())

    def test_proposals_and_reasons_need_current_evidence(self):
        def row(proposed, planned):
            return tuple({'Import proposal': proposed, 'Move proposal': proposed, 'Plan fixture': planned}.get(name, True)
                         for name in COLUMNS)

        rows = {'aws_a': row(True, True), 'aws_b': row(False, False)}
        planned, withheld = ({'aws_a'}, {'aws_a'}), {'aws_b': {'import': ['missing_fixture', 'no_importer']}}
        check_proposals(rows, planned, withheld, {'aws_b'})
        for changes, message in (
            ({'planned': (set(), {'aws_a'})}, 'Import proposal without its own functional plan'),
            ({'planned': ({'aws_a'}, {'aws_a', 'aws_b'})}, 'Move proposal without its own functional plan'),
            ({'withheld': {}}, 'proposal does not match its reasons: aws_b'),
            ({'withheld': {**withheld, 'aws_a': {'import': ['identity']}}}, 'proposal does not match its reasons: aws_a'),
            ({'withheld': {'aws_b': {'import': ['no_importer']}}}, 'stale fixture reason: aws_b'),
            ({'not_importable': set()}, 'stale importer reason: aws_b'),
        ):
            with self.subTest(message=message), self.assertRaisesRegex(ValueError, message):
                check_proposals(**{'rows': rows, 'planned': planned, 'withheld': withheld, 'not_importable': {'aws_b'}, **changes})

    def test_move_only_fixture_is_not_import_evidence(self):
        imports, moves = proposal_types()
        self.assertEqual(moves - imports, {
            'aws_autoscaling_group', 'aws_db_instance', 'aws_docdb_cluster', 'aws_docdb_cluster_instance',
            'aws_eks_addon', 'aws_eks_cluster', 'aws_eks_fargate_profile', 'aws_eks_identity_provider_config', 'aws_kms_alias',
            'aws_neptune_cluster', 'aws_neptune_cluster_instance', 'aws_rds_cluster', 'aws_redshift_cluster'})

    def test_plan_claim_cannot_borrow_opt_in_fixture(self):
        pin = {'version': '1', 'families': {'aws_sqs_queue': 'P'},
               'opt_in': {'fixture': 'aws', 'version': '2'}}
        with self.assertRaisesRegex(ValueError, 'aws_sqs_queue'):
            plan_types(pin)
