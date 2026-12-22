# SPDX-License-Identifier: Apache-2.0

from contextlib import contextmanager


def vault_case(key, resources, *, indexes, collections, details, expected, filters=(), sensitive=(), individually=()):
    host = 'vault.example.test'
    token = 'fixture-vault-token-only'
    namespace = 'engineering/team'
    discovery = [*indexes, *collections]
    unexpected = []

    def route(method, target, path, query, headers, body):
        if target == host and method == 'GET' and not body and headers.get('X-Vault-Token') == token:
            # The provider bootstraps before setting the resource namespace.
            if path == '/v1/sys/seal-status':
                return 200, {'initialized': True, 'sealed': False, 'standby': False, 'version': '1.21.0'}
            if path == '/v1/auth/token/lookup-self':
                return 200, {'data': {'policies': ['default'], 'id': token, 'ttl': 3600, 'renewable': False}}
            if headers.get('X-Vault-Namespace') == namespace:
                if path in collections and query == {'list': ['true']}:
                    keys = collections[path]
                    return 200, {'data': keys if isinstance(keys, dict) else {'keys': keys}}
                if not query and path in indexes:
                    return 200, {'data': indexes[path]}
                if not query and path in details:
                    return 200, {'data': details[path]}
        unexpected.append((method, path))
        return 403, {'errors': ['forbidden']}

    @contextmanager
    def serve(tools, denied):
        from functional import serve as serve_http

        # A 403 alone is insufficient: even an ignored request for a secret,
        # a child token or an unselected mount must fail the qualification.
        # Denying one path at a time also exposes a swallowed later 403.
        active = {}

        def checked(method, target, path, query, headers, body):
            deny = active['server'].deny
            if deny == path or (deny is True and path in discovery):
                return 403, {'errors': [denied]}
            return route(method, target, path, query, headers, body)

        with serve_http({'route': checked, 'discovery': []}) as server:
            active['server'] = server
            class VaultHandler(server.RequestHandlerClass):
                do_DELETE = do_PATCH = server.RequestHandlerClass.do_POST

            server.RequestHandlerClass = VaultHandler
            yield server
        if unexpected:
            raise RuntimeError(f'unexpected Vault requests: {unexpected}')

    return dict(args=[key, '--resources=' + resources, *filters], hosts=[host],
                env={'VAULT_TOKEN': token, 'VAULT_ADDR': 'https://' + host, 'VAULT_NAMESPACE': namespace},
                sensitive=[token, *sensitive], serve=serve, route=route,
                expected=expected, discovery=discovery, reads=list(details),
                deny_individually=[True, *individually])


def case(key):
    base = '/v1/sys/policies/acl'
    policy = '# ${literal.name} %{literal}\npath "apps/data/example" {\n  capabilities = ["read"]\n}\n'
    return vault_case(key, 'policy', indexes={},
                      collections={base: ['root', 'default', 'response-wrapping', 'control-group',
                                          'default-ceiling', 'example', 'apps.read']},
                      details={base + '/' + name: {'name': name, 'policy': policy}
                               for name in ('example', 'apps.read')},
                      expected={'vault_policy': ['apps.read', 'example']})
