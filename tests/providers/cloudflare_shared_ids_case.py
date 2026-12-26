# SPDX-License-Identifier: Apache-2.0
"""The provider reads one ID for a bucket in every jurisdiction and for a setting in every zone."""
from cloudflare_case import ACCOUNT_ID, ZONE, ZONES, cloudflare_case, page

BASE = f'/client/v4/accounts/{ACCOUNT_ID}'
BUCKETS = f'{BASE}/r2/buckets'
BUCKET = f'{BUCKETS}/logs'
JURISDICTIONS = ('default', 'eu', 'fedramp')


def case(key):
    zones = [ZONE, {**ZONE, 'id': 'd' * 32, 'name': 'example.org'}]
    settings = {f"{ZONES}/{zone['id']}/settings": level for zone, level in zip(zones, ('1.2', '1.3'))}

    def setting(value):
        return {'id': 'min_tls_version', 'value': value, 'editable': True, 'modified_on': '2025-01-02T03:04:05Z'}

    def get(path, query):
        if path == ZONES:
            return page(query, 50, *zones)
        if path in settings:
            return {'result': [setting(settings[path])]}
        parent, _, name = path.rpartition('/')
        if name == 'min_tls_version' and parent in settings:
            return {'result': setting(settings[parent])}
        if path in (f'{BASE}/storage/kv/namespaces', f'{BASE}/queues', f'{BASE}/d1/database'):
            return page(query, 50)
        return None

    fixture = cloudflare_case(
        key, 'storage,settings',
        {'cloudflare_r2_bucket': [f'logs/{name}' for name in JURISDICTIONS],
         'cloudflare_zone_setting': [f"min_tls_version/{zone['id']}" for zone in zones]},
        [BUCKETS, ZONES, *settings], [BUCKET, *(f'{path}/min_tls_version' for path in settings)], get, account=True,
    )
    shared = fixture['route']

    def route(method, host, path, query, headers, body):
        jurisdiction = headers.get('cf-r2-jurisdiction', 'default')
        if path in (BUCKETS, BUCKET) and jurisdiction in JURISDICTIONS and headers.get('Authorization'):
            bucket = {'name': 'logs', 'location': 'WEUR', 'storage_class': 'Standard',
                      'creation_date': '2025-01-02T03:04:05Z', 'jurisdiction': jurisdiction}
            result = {'buckets': [bucket]} if path == BUCKETS else bucket
            return 200, {'success': True, 'errors': [], 'messages': [], 'result': result}
        response = shared(method, host, path, query, headers, body)
        if response is None and method == 'GET' and headers.get('Authorization'):
            # Neither the bucket nor the zone has any optional configuration.
            return 404, {'success': False, 'errors': [{'code': 1, 'message': 'not found'}], 'messages': [], 'result': None}
        return response

    return dict(
        fixture, route=route,
        args=[key, '--resources=storage,settings', '--filter=r2_bucket=logs', '--filter=zone_setting=min_tls_version'],
        identity=lambda kind, attrs: f"{attrs['id']}/{attrs['jurisdiction' if kind == 'cloudflare_r2_bucket' else 'zone_id']}",
    )
