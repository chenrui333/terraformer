# SPDX-License-Identifier: Apache-2.0
"""The provider reads one ID for the buckets of one name in every jurisdiction."""
from cloudflare_case import ACCOUNT_ID, cloudflare_case, page

BASE = f'/client/v4/accounts/{ACCOUNT_ID}'
BUCKETS = f'{BASE}/r2/buckets'
BUCKET = f'{BUCKETS}/logs'
JURISDICTIONS = ('default', 'eu', 'fedramp')


def case(key):
    def get(path, query):
        if path in (f'{BASE}/storage/kv/namespaces', f'{BASE}/queues', f'{BASE}/d1/database'):
            return page(query, 50)
        return None

    fixture = cloudflare_case(
        key, 'storage', {'cloudflare_r2_bucket': [f'logs/{name}' for name in JURISDICTIONS]},
        [BUCKETS], [BUCKET], get, account=True,
    )
    children = {f'{BUCKET}/{name}' for name in ('cors', 'lifecycle', 'lock', 'domains/custom')}
    children |= {f'{BASE}/event_notifications/r2/logs/configuration', f'{BASE}/r2-catalog/logs'}
    shared = fixture['route']

    def route(method, host, path, query, headers, body):
        authorized = method == 'GET' and headers.get('Authorization') == f"Bearer {fixture['sensitive'][0]}"
        jurisdiction = headers.get('cf-r2-jurisdiction', 'default')
        if authorized and path in (BUCKETS, BUCKET) and jurisdiction in JURISDICTIONS:
            bucket = {'name': 'logs', 'location': 'WEUR', 'storage_class': 'Standard',
                      'creation_date': '2025-01-02T03:04:05Z', 'jurisdiction': jurisdiction}
            result = {'buckets': [bucket]} if path == BUCKETS else bucket
            return 200, {'success': True, 'errors': [], 'messages': [], 'result': result}
        if authorized and path in children:
            # The bucket has no optional configuration.
            return 404, {'success': False, 'errors': [{'code': 1, 'message': 'not found'}], 'messages': [],
                         'result': None}
        return shared(method, host, path, query, headers, body)

    return dict(
        fixture, route=route, args=[*fixture['args'], '--filter=r2_bucket=logs'],
        identity=lambda kind, attrs: f"{attrs['id']}/{attrs['jurisdiction']}",
    )
