# SPDX-License-Identifier: Apache-2.0
import contextlib
import subprocess
import tempfile
import unittest

from affected import affected, select


class Selection(unittest.TestCase):
    def test_shared_sdk_and_aliases(self):
        imports = [('azure', ['example.com/cloud/sdk/network']), ('aws', ['example.com/cloud/sdk-extra'])]
        files = ['providers/gcp/compute.go', 'providers/aws/sqs_test.go', 'cmd/provider_cmd_vault.go',
                 'tests/providers/github_repositories_case.py', 'tests/kubernetes/import_test.go']
        available = {'azurerm', 'google', 'google-beta', 'aws', 'github', 'kubernetes'}
        self.assertEqual(affected(files, {'example.com/cloud/sdk'}, imports, available),
                         ['azurerm', 'github', 'google', 'google-beta', 'kubernetes'])

    def test_yandex_grpc_fixture(self):
        self.assertEqual(affected(['tests/providers/yandex/main.go'], set(), [], {'aws', 'yandex'}), ['yandex'])

    def test_shared_helpers(self):
        available = {'aws', 'azuread', 'azurerm', 'vault'}
        for file, expected in {'aws_api.py': ['aws'], 'aws_json.py': ['aws'], 'azuread_case.py': ['azuread', 'azurerm'],
                               'test_functional.py': [], 'affected.py': []}.items():
            with self.subTest(file=file):
                self.assertEqual(affected(['tests/providers/' + file], set(), [], available), expected)

    def test_shared_paths_select_every_case(self):
        for file in ('tests/providers/functional.py', 'tests/providers/functional.sh', 'tests/providers/qualify.py',
                     'terraformutils/hcl.go', 'terraformutils/terraformoutput/journal.go', 'cmd/import.go', 'main.go',
                     'internal/credentials/sensitive.json', 'terraformutils/argument_defaults.json'):
            with self.subTest(file=file):
                self.assertEqual(affected([file], set(), [], {'aws'}), ['all'])
        self.assertEqual(affected(['terraformutils/hcl_test.go', 'cmd/import_test.go'], set(), [], {'aws'}), [])

    def test_internal_packages_are_shared(self):
        for package in ('inventory', 'adoption', 'comparison', 'unsupportedresources', 'nested/shared'):
            with self.subTest(package=package):
                path = f'internal/{package}/scan'
                self.assertEqual(affected([path + '.go'], set(), [], {'aws', 'github'}), ['all'])
                self.assertEqual(affected([path + '_test.go'], set(), [], {'aws'}), [])

    def test_production_renamed_to_test_still_selects_all(self):
        with tempfile.TemporaryDirectory() as root, contextlib.chdir(root):
            def git(*args, data=''):
                return subprocess.check_output(['git', *args], input=data, text=True).strip()

            git('init', '-q')
            git('config', 'diff.renames', 'true')
            blob = git('hash-object', '-w', '--stdin', data='package example\n')

            def tree(name):
                inner = git('mktree', data=f'100644 blob {blob}\t{name}\n')
                return git('mktree', data=f'040000 tree {inner}\tinternal\n')

            before = tree('helper.go')
            after = tree('helper_test.go')
            self.assertEqual(select(before, after), ['all'])

    def test_no_supported_target(self):
        self.assertEqual(affected(['providers/unqualified/client.go'], set(), [], {'aws'}), [])
