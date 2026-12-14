# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-vault-token-only'
    base = '/v1/sys/policies/acl'
    policy = 'path "apps/data/example" {\n  capabilities = ["read"]\n}\n'

    def route(method, host, path, query, headers, body):
        if path in ('/v1/sys/health', '/v1/sys/seal-status'):
            return 200, {'initialized': True, 'sealed': False, 'standby': False, 'version': '1.21.0'}
        if headers.get('X-Vault-Token') != token:
            return 403, {'errors': ['forbidden']}
        if path == '/v1/auth/token/lookup-self':
            return 200, {'data': {'policies': ['default'], 'id': token, 'ttl': 3600, 'renewable': False}}
        if method in ('LIST', 'GET') and path.rstrip('/') == base:
            return 200, {'data': {'keys': ['root', 'default', 'example']}}
        if method == 'GET' and path == base + '/example':
            return 200, {'data': {'name': 'example', 'policy': policy}}
        return None

    return dict(args=[key, '--resources=policy'], hosts=['vault.example.test'],
                env={'VAULT_TOKEN': token, 'VAULT_ADDR': 'https://vault.example.test'},
                sensitive=[token], route=route,
                expected={'vault_policy': ['example']}, discovery=[base], reads=[base + '/example'])
