# SPDX-License-Identifier: Apache-2.0
import unittest

from affected import affected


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

    def test_no_supported_target(self):
        self.assertEqual(affected(['providers/unqualified/client.go'], set(), [], {'aws'}), [])
