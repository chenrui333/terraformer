# SPDX-License-Identifier: Apache-2.0
"""Secret metadata only: neither discovery nor refresh may list or access a secret version."""
from google_case import PROJECT, REGION, adc_case, pages


def case(key):
    host = 'secretmanager.googleapis.com'
    root = f'/v1/projects/{PROJECT}/secrets'

    # Secret Manager names resources by project number, not the requested project ID.
    def secret(name, **fields):
        return {'name': f'projects/123456789012/secrets/{name}', 'createTime': '2025-01-01T00:00:00.000000Z',
                'etag': '"162aaaaaaaaaaa"', 'replication': {'automatic': {}}, **fields}

    secrets = [
        secret('orders-password', annotations={'runbook': 'Rotate ${orders}', 'reviewed': ''}, labels={'team': 'orders', 'on-call': '', 'goog-terraform-provisioned': 'true'}, versionDestroyTtl='86400s',
               topics=[{'name': f'projects/{PROJECT}/topics/rotate'}],
               rotation={'nextRotationTime': '2030-01-01T00:00:00Z', 'rotationPeriod': '2592000s'}),
        secret('signing-key', replication={'userManaged': {'replicas': [{'location': REGION}, {'location': 'us-east1'}]}}),
        secret('plain'),
    ]
    managed = secret('service-owned', labels={'goog-managed-by': 'fixture'})
    fixture = adc_case(
        key, 'secretManager', discovery={(host, root): pages('secrets', [secrets[0], managed], secrets[1:])},
        reads={(host, f'{root}/{s["name"].rsplit("/", 1)[1]}'): s for s in secrets},
        expected={'google_secret_manager_secret': [
            f'projects/{PROJECT}/secrets/orders-password|auto|86400s|orders|Rotate ${{orders}}',
            f'projects/{PROJECT}/secrets/plain|auto|||',
            f'projects/{PROJECT}/secrets/signing-key|{REGION},us-east1|||']})

    def identity(kind, attrs):
        replication = attrs['replication'][0]
        where = 'auto' if replication['auto'] else ','.join(r['location'] for r in replication['user_managed'][0]['replicas'])
        return '|'.join([attrs['id'], where, attrs['version_destroy_ttl'] or '', (attrs['labels'] or {}).get('team', ''),
                         (attrs['annotations'] or {}).get('runbook', '')])

    fixture['identity'] = identity
    return fixture
