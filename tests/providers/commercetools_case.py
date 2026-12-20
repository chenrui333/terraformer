# SPDX-License-Identifier: Apache-2.0

from base64 import b64encode
from urllib.parse import parse_qs


def case(key):
    auth = 'auth.commercetools.fixture.test'
    api = 'api.commercetools.fixture.test'
    project = 'warehouse'
    scope = f'view_products:{project}'
    client = 'inventory'
    secret = 'synthetic-commercetools-client-secret'
    basic = b64encode(f'{client}:{secret}'.encode()).decode()
    token = 'synthetic-commercetools-access-token'
    collection = f'/{project}/channels'
    channels = [
        {'id': f'62000000-0000-4000-8000-00000000000{i}', 'key': name, 'name': {'en': name},
         'version': i, 'roles': ['InventorySupply'], 'createdAt': '2026-01-01T00:00:00Z',
         'lastModifiedAt': '2026-01-02T00:00:00Z'}
        for i, name in enumerate(('east', 'west'), 1)
    ]
    details = {f"{collection}/{channel['id']}": channel for channel in channels}

    def route(method, host, path, query, headers, body):
        if host == auth and method == 'POST' and path == '/oauth/token':
            form = parse_qs(body.decode())
            if (headers.get('Authorization') == f'Basic {basic}' and form.get('scope') == [scope]
                    and form.get('grant_type') == ['client_credentials']):
                return 200, {'access_token': token, 'token_type': 'Bearer', 'expires_in': 3600, 'scope': scope}
            return None
        if host != api or method != 'GET' or headers.get('Authorization') != f'Bearer {token}':
            return None
        if path == collection and query.get('sort') == ['id asc']:
            if 'where' not in query:
                page = channels[:1]
            elif query['where'] == ['id > :lastId'] and 'var.lastId' in query:
                page = [c for c in channels if c['id'] > query['var.lastId'][0]][:1]
            else:
                return None
            return 200, {'limit': 1, 'offset': 0, 'count': len(page), 'results': page}
        if path in details:
            return 200, details[path]
        return None

    return {
        'args': [key, '--resources=channel'], 'hosts': [api, auth],
        'env': {'CTP_CLIENT_ID': client, 'CTP_CLIENT_SECRET': secret, 'CTP_PROJECT_KEY': project,
                'CTP_CLIENT_SCOPE': scope, 'CTP_SCOPES': scope,
                'CTP_BASE_URL': f'https://{api}', 'CTP_API_URL': f'https://{api}',
                'CTP_TOKEN_URL': f'https://{auth}', 'CTP_AUTH_URL': f'https://{auth}'},
        'sensitive': [secret, basic, token], 'discovery': [collection], 'reads': list(details),
        'expected': {'commercetools_channel': sorted(c['id'] for c in channels)}, 'route': route,
    }
