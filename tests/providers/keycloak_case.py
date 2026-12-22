# SPDX-License-Identifier: Apache-2.0

from urllib.parse import parse_qs


def case(key):
    host_name = 'keycloak.fixture.test'
    client = 'inventory'
    secret = 'synthetic-keycloak-client-secret'
    token = 'synthetic-keycloak-access-token'
    realm = {'id': '60000000-0000-4000-8000-000000000001', 'realm': 'engineering', 'enabled': True}
    base = f"/admin/realms/{realm['realm']}"
    member = {'id': '61000000-0000-4000-8000-000000000001', 'name': 'reader', 'containerId': realm['id']}
    role = {'id': '61000000-0000-4000-8000-000000000002', 'name': 'reviewer', 'containerId': realm['id'],
            'description': 'Review changes', 'composite': True, 'clientRole': False}
    detail = f"{base}/roles-by-id/{role['id']}"
    routes = {
        '/admin/serverinfo': {'systemInfo': {'version': '26.4.0'}},
        base: realm,
        base + '/authentication/required-actions': [],
        base + '/authentication/flows': [],
        base + '/components': [],
        base + '/groups': [],
        base + '/default-groups': [],
        base + '/users': [],
        base + '/client-scopes': [],
        base + '/clients': [],
        base + '/roles': [member, role],
        detail: role,
        detail + '/composites': [member],
    }

    def route(method, host, path, query, headers, body):
        if host != host_name:
            return None
        if method == 'POST' and path == '/realms/master/protocol/openid-connect/token':
            form = parse_qs(body.decode())
            if (form.get('grant_type') == ['client_credentials'] and form.get('client_id') == [client]
                    and form.get('client_secret') == [secret]):
                return 200, {'access_token': token, 'token_type': 'Bearer', 'expires_in': 3600}
        if method == 'GET' and headers.get('Authorization') == f'Bearer {token}' and path in routes:
            return 200, routes[path]
        return None

    return {
        'args': [key, '--resources=realms', f"--targets={realm['realm']}", f"--filter=Name=id;Value={role['id']}"],
        'env': {'KEYCLOAK_URL': f'https://{host_name}', 'KEYCLOAK_REALM': 'master',
                'KEYCLOAK_CLIENT_ID': client, 'KEYCLOAK_CLIENT_SECRET': secret},
        'hosts': [host_name], 'sensitive': [secret, token],
        'discovery': [f'{base}/{name}' for name in (
            'roles', 'authentication/required-actions', 'authentication/flows', 'components', 'groups', 'default-groups',
            'users',
            'client-scopes', 'clients')],
        'reads': [detail, detail + '/composites'],
        'expected': {'keycloak_role': [role['id']]}, 'route': route,
    }
