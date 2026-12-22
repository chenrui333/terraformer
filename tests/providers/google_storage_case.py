# SPDX-License-Identifier: Apache-2.0
"""Storage JSON API: bucket metadata and non-authoritative IAM v3 grants."""
from google_case import COMPUTE, PROJECT, adc_case


def case(key):
    host = 'storage.googleapis.com'
    number = '123456789012'
    name = 'terraformer-fixture-archive'
    collection = '/storage/v1/b'
    bucket_path = f'{collection}/{name}'
    policy_path = f'{bucket_path}/iam'
    bucket = {
        'kind': 'storage#bucket', 'id': name, 'name': name, 'projectNumber': number,
        'selfLink': f'https://{host}{bucket_path}',
        'location': 'US-CENTRAL1', 'locationType': 'region', 'storageClass': 'STANDARD',
        'timeCreated': '2025-01-01T00:00:00.000Z', 'updated': '2025-01-01T00:00:00.000Z',
        'versioning': {'enabled': True},
        'iamConfiguration': {
            'uniformBucketLevelAccess': {'enabled': True}, 'publicAccessPrevention': 'enforced',
        },
    }

    def buckets(query):
        if query.get('project') == [PROJECT]:
            return {'kind': 'storage#buckets', 'items': [bucket]}
        return None

    def policy(query):
        if query.get('optionsRequestedPolicyVersion') != ['3']:
            return None
        return {
            'kind': 'storage#policy', 'resourceId': f'projects/_/buckets/{name}',
            'version': 3, 'etag': 'BwYAAAAAAAE=',
            'bindings': [
                {'role': 'roles/storage.legacyBucketOwner', 'members': [f'projectOwner:{PROJECT}']},
                {'role': 'roles/storage.objectViewer', 'members': [
                    'group:readers@example.org', 'deleted:user:former@example.org?uid=123456789',
                ]},
                {'role': 'roles/storage.objectViewer', 'members': ['user:Auditor@example.org'],
                 'condition': {'title': 'review', 'description': 'Audit ${archive}',
                               'expression': 'request.time < timestamp("2030-01-01T00:00:00Z")'}},
            ],
        }

    grant = f'b/{name}/roles/storage.objectViewer'
    fixture = adc_case(
        key, 'gcs',
        discovery={(host, collection): buckets,
                   (host, f'{bucket_path}/notificationConfigs'): {'kind': 'storage#notifications', 'items': []}},
        # Terraformer and the plugin both request version 3. Each plan must read the policy again.
        reads={(host, bucket_path): bucket, (host, policy_path): policy},
        # Only the first bucket read has no project in state; resolve its number through Compute.
        lookups={(COMPUTE, f'/compute/v1/projects/{number}'): {'kind': 'compute#project', 'id': number, 'name': PROJECT}},
        expected={'google_storage_bucket': [name], 'google_storage_bucket_iam_member': [
            f'{grant}/group:readers@example.org',
            f'{grant}/user:auditor@example.org/review/Audit ${{archive}}/request.time < timestamp("2030-01-01T00:00:00Z")',
        ]},
    )
    # The importer reads the policy itself, before the provider refresh.
    fixture['deny_individually'] = [policy_path]
    return fixture
