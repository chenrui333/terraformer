# SPDX-License-Identifier: Apache-2.0

from vault_case import case as policy_case


def case(key):
    fixture = policy_case(key)
    bootstrap = fixture['route']
    mounts = {
        'directory/staff/': {'type': 'ldap'},
        'sso/': {'type': 'okta'},
        # The Okta importer cannot represent nested mount paths.
        'nested/sso/': {'type': 'okta'},
        'token/': {'type': 'token'},
    }
    collections = {
        '/v1/auth/directory/staff/groups': ['readers', 'editors'],
        '/v1/auth/directory/staff/users': ['operator'],
        '/v1/auth/sso/groups': ['readers'],
    }
    details = {
        '/v1/auth/directory/staff/groups/readers': {'policies': ['read']},
        '/v1/auth/directory/staff/groups/editors': {'policies': ['write', 'read']},
        '/v1/auth/directory/staff/users/operator': {'groups': 'readers,editors', 'policies': ['audit']},
        '/v1/auth/sso/groups/readers': {'policies': ['read']},
    }

    def route(method, host, path, query, headers, body):
        if host not in fixture['hosts']:
            return None
        if not path.startswith(('/v1/sys/auth', '/v1/auth/directory/', '/v1/auth/sso/')):
            return bootstrap(method, host, path, query, headers, body)
        if headers.get('X-Vault-Token') != fixture['env']['VAULT_TOKEN']:
            return 403, {'errors': ['forbidden']}
        if method == 'GET' and path == '/v1/sys/auth':
            return 200, {'data': mounts}
        if method in ('LIST', 'GET') and path.rstrip('/') in collections:
            return 200, {'data': {'keys': collections[path.rstrip('/')]}}
        if method == 'GET' and path in details:
            return 200, {'data': details[path]}
        return None

    fixture.update(args=[key, '--resources=ldap_auth_backend_group,ldap_auth_backend_user,okta_auth_backend_group'],
                   route=route, discovery=['/v1/sys/auth', *collections], reads=list(details),
                   expected={
                       'vault_ldap_auth_backend_group': ['auth/directory/staff/groups/editors',
                                                         'auth/directory/staff/groups/readers'],
                       'vault_ldap_auth_backend_user': ['auth/directory/staff/users/operator'],
                       'vault_okta_auth_backend_group': ['sso/readers'],
                   })
    return fixture
