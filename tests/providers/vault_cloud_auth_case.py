# SPDX-License-Identifier: Apache-2.0
"""Cloud login constraints and policy grants; no credential or login routes."""
from vault_case import vault_case


def case(key):
    mounts = {
        'ram/': {'type': 'alicloud'},
        'nested/ram/': {'type': 'alicloud'},  # fixed-position importer cannot read nested mounts
        'build/aws/': {'type': 'aws'},
        'other/aws/': {'type': 'aws'},
        'build/azure/': {'type': 'azure'},
        'build/gcp/': {'type': 'gcp'},
    }
    token = {'token_policies': ['artifacts-read'], 'token_ttl': 600, 'token_type': 'default'}
    collections = {
        '/v1/auth/ram/role': ['publisher'],
        '/v1/auth/build/aws/role': ['publisher', 'unselected'],
        '/v1/auth/build/azure/role': ['publisher'],
        '/v1/auth/build/gcp/role': ['publisher', 'worker'],
    }
    details = {
        '/v1/auth/ram/role/publisher': {**token, 'arn': 'acs:ram::1234567890123456:role/publisher'},
        '/v1/auth/build/aws/role/publisher': {
            **token, 'auth_type': 'iam', 'bound_iam_principal_arn': ['arn:aws:iam::123456789012:role/publisher'],
            'resolve_aws_unique_ids': True, 'allow_instance_migration': False, 'disallow_reauthentication': False,
        },
        '/v1/auth/build/azure/role/publisher': {
            **token, 'bound_service_principal_ids': ['10000000-0000-4000-8000-000000000001'],
            'bound_subscription_ids': ['20000000-0000-4000-8000-000000000001'],
        },
        '/v1/auth/build/gcp/role/worker': {
            **token, 'type': 'gce', 'bound_projects': ['fixture-build'], 'add_group_aliases': False,
            'bound_labels': {'purpose': 'build'}, 'bound_zones': ['us-central1-a'],
        },
        '/v1/auth/build/gcp/role/publisher': {
            **token, 'type': 'iam', 'bound_projects': ['fixture-build'], 'max_jwt_exp': 900,
            'add_group_aliases': False, 'allow_gce_inference': False,
            'bound_service_accounts': ['publisher@fixture-build.iam.gserviceaccount.com'],
        },
    }
    expected = {
        'vault_alicloud_auth_backend_role': ['auth/ram/role/publisher'],
        'vault_aws_auth_backend_role': ['auth/build/aws/role/publisher'],
        'vault_azure_auth_backend_role': ['auth/build/azure/role/publisher'],
        'vault_gcp_auth_backend_role': ['auth/build/gcp/role/publisher', 'auth/build/gcp/role/worker'],
    }

    def identity(kind, attrs):
        path = 'auth/' + attrs['backend'] + '/role/' + attrs['role']
        if attrs['id'] != path or attrs['token_policies'] != token['token_policies']:
            raise RuntimeError(f'{kind} lost its mount, role or policy binding')
        if attrs['role'] == 'worker' and (attrs['bound_labels'], attrs['bound_zones']) != (['purpose:build'], ['us-central1-a']):
            raise RuntimeError('lost GCE constraints')
        return path

    fixture = vault_case(key, ','.join(kind.removeprefix('vault_') for kind in expected),
                         indexes={'/v1/sys/auth': mounts}, collections=collections, details=details,
                         filters=['--filter=aws_auth_backend_role=auth/build/aws/role/publisher'], expected=expected)
    fixture['identity'] = identity
    return fixture
