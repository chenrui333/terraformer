# SPDX-License-Identifier: Apache-2.0
"""Token quotas with a limit for only the hour or only the day."""
from urllib.parse import parse_qs


def case(key):
    hostname = 'auth0.fixture.test'
    secret = 'synthetic-auth0-qualification-secret'
    token = 'synthetic-auth0-management-token'
    clients = '/api/v2/clients'
    settings = '/api/v2/tenants/settings'
    client = {'client_id': 'fixtureclient0000000000000000001', 'name': 'Reports', 'app_type': 'non_interactive', 'is_first_party': True,
              'oidc_conformant': True, 'grant_types': ['client_credentials'], 'cross_origin_auth': False, 'sso_disabled': False,
              'jwt_configuration': {'alg': 'RS256', 'lifetime_in_seconds': 36000, 'secret_encoded': False},
              'token_quota': {'client_credentials': {'enforce': True, 'per_hour': 100}}}
    tenant = {'friendly_name': 'Fixture', 'support_email': 'ops@example.test', 'support_url': 'https://support.example.test',
              'session_lifetime': 168, 'idle_session_lifetime': 72, 'sandbox_version': '22', 'enabled_locales': ['en'],
              'flags': {'enable_client_connections': False}, 'session_cookie': {'mode': 'persistent'},
              'default_token_quota': {'clients': {'client_credentials': {'enforce': True, 'per_day': 5000}},
                                      'organizations': {'client_credentials': {'enforce': False, 'per_hour': 200}}}}
    detail = f'{clients}/{client["client_id"]}'

    def route(method, host, path, query, headers, body):
        if host != hostname:
            return None
        if method == 'POST' and path == '/oauth/token':
            if parse_qs(body.decode()).get('grant_type') != ['client_credentials']:
                return None
            return 200, {'access_token': token, 'token_type': 'Bearer', 'expires_in': 3600}
        if method != 'GET' or headers.get('Authorization') != f'Bearer {token}':
            return None
        if path == clients:
            # The v3 offset pager requests an empty page to terminate.
            found = [client] if query.get('page', ['0']) == ['0'] else []
            return 200, {'clients': found, 'start': 1 - len(found), 'limit': 1, 'total': 1}
        return {settings: (200, tenant), detail: (200, client)}.get(path)

    return dict(args=[key, '--resources=auth0_client,auth0_tenant'], hosts=[hostname],
                env={'AUTH0_DOMAIN': hostname, 'AUTH0_CLIENT_ID': 'fixture-inventory', 'AUTH0_CLIENT_SECRET': secret},
                sensitive=[secret, token], route=route, discovery=[clients, settings], reads=[detail, settings],
                expected={'auth0_client': ['Reports'], 'auth0_tenant': ['Fixture']},
                identity=lambda kind, attrs: attrs['name' if kind == 'auth0_client' else 'friendly_name'])
