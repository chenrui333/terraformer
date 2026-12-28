# SPDX-License-Identifier: Apache-2.0
"""Clients, scopes, groups and users of one realm, without its built-in objects."""
import keycloak_case


def case(key):
    config = keycloak_case.case(key)
    common = config['route']
    base = '/admin/realms/engineering'

    def uid(number):
        return f'62000000-0000-4000-8000-{number:012d}'

    client_id, account, scope_id, mapper_id = uid(1), uid(2), uid(3), uid(4)
    management, view_users, role_id = uid(5), uid(6), uid(7)
    parent_id, child_id, user_id = uid(8), uid(9), uid(10)
    secret = 'synthetic-exported-client-secret'
    mapper = {'id': mapper_id, 'name': 'orders audience', 'protocol': 'openid-connect',
              'protocolMapper': 'oidc-audience-mapper',
              'config': {'included.custom.audience': 'https://orders.example.test', 'access.token.claim': 'true',
                         'id.token.claim': 'false', 'introspection.token.claim': 'true'}}
    client = {
        'id': client_id, 'clientId': 'orders', 'name': 'Orders', 'description': 'Order service', 'enabled': True,
        'protocol': 'openid-connect', 'clientAuthenticatorType': 'client-secret', 'secret': secret,
        'publicClient': False, 'bearerOnly': False, 'standardFlowEnabled': True, 'implicitFlowEnabled': False,
        'directAccessGrantsEnabled': False, 'serviceAccountsEnabled': True, 'frontchannelLogout': False,
        'authorizationServicesEnabled': False, 'redirectUris': ['https://orders.example.test/callback'],
        'webOrigins': ['https://orders.example.test'], 'adminUrl': '', 'baseUrl': '/', 'rootUrl': 'https://orders.example.test',
        'fullScopeAllowed': False, 'consentRequired': False, 'alwaysDisplayInConsole': False,
        'authenticationFlowBindingOverrides': {},
        'attributes': {'pkce.code.challenge.method': 'S256', 'client.secret.creation.time': '1767225600',
                       'use.refresh.tokens': 'true', 'backchannel.logout.session.required': 'true'},
        'protocolMappers': [mapper],
    }
    # Built-in objects have no detail routes, so reading one fails the case.
    builtin_clients = [{'id': management, 'clientId': 'realm-management'}, {'id': uid(20), 'clientId': 'account'}]
    scope = {'id': scope_id, 'name': 'orders:read', 'description': 'Read orders', 'protocol': 'openid-connect',
             'attributes': {'display.on.consent.screen': 'true', 'consent.screen.text': 'Read your orders',
                            'include.in.token.scope': 'true', 'include.in.openid.provider.metadata': 'false', 'gui.order': '4'}}
    profile = {'id': uid(21), 'name': 'profile', 'protocol': 'openid-connect', 'attributes': {}}
    offline = {'id': uid(22), 'name': 'offline_access', 'protocol': 'openid-connect', 'attributes': {}}
    role = {'id': role_id, 'name': 'deployer', 'description': 'Deploys', 'composite': False, 'clientRole': False,
            'containerId': '60000000-0000-4000-8000-000000000001'}
    default_role = dict(role, id=uid(23), name='default-roles-engineering', composite=True)
    grant = {'id': view_users, 'name': 'view-users', 'clientRole': True, 'containerId': management}
    parent = {'id': parent_id, 'name': 'platform', 'path': '/platform', 'attributes': {'cost-center': ['42']}}
    child = {'id': child_id, 'name': 'release', 'path': '/platform/release', 'attributes': {}, 'realmRoles': ['deployer']}
    user = {'id': user_id, 'username': 'alex', 'email': 'alex@example.test', 'emailVerified': True, 'firstName': 'Alex',
            'lastName': 'Doe', 'enabled': True, 'attributes': {'team': ['platform']}, 'requiredActions': []}
    lists = {
        base + '/authentication/flows': [{'id': uid(24), 'alias': 'browser', 'builtIn': True, 'topLevel': True}],
        base + '/default-groups': [parent],
        base + '/client-scopes': [profile, offline, scope],
        base + '/clients': [*builtin_clients, client],
        base + '/roles': [default_role, role],
        f'{base}/clients/{client_id}/roles': [],
        f'{base}/clients/{client_id}/default-client-scopes': [profile, scope],
        f'{base}/clients/{client_id}/optional-client-scopes': [offline],
        f'{base}/users/{account}/role-mappings': {'clientMappings': {'realm-management': {
            'id': management, 'client': 'realm-management', 'mappings': [grant]}}},
    }
    members = {f'{base}/groups/{parent_id}/members': [], f'{base}/groups/{child_id}/members': [user]}
    details = {
        f'{base}/clients/{client_id}': client,
        f'{base}/clients/{client_id}/client-secret': {'type': 'secret', 'value': secret},
        f'{base}/clients/{client_id}/service-account-user': {'id': account, 'username': 'service-account-orders'},
        f'{base}/clients/{client_id}/protocol-mappers/models/{mapper_id}': mapper,
        f'{base}/clients/{management}/roles/view-users': grant,
        f'{base}/users/{account}/role-mappings/clients/{management}': [grant],
        f'{base}/client-scopes/{scope_id}': scope,
        f'{base}/roles-by-id/{role_id}': role,
        f'{base}/groups/{parent_id}': parent,
        f'{base}/groups/{child_id}': child,
        f'{base}/group-by-path/platform/': parent,
        f'{base}/groups/{child_id}/role-mappings': {'realmMappings': [role]},
        f'{base}/users/{user_id}': user,
    }

    def route(method, host, path, query, headers, body):
        if method == 'GET' and headers.get('Authorization') == 'Bearer ' + config['sensitive'][1]:
            if path == base + '/groups':
                # Without a search the server leaves out every subgroup.
                if query == {'search': ['']}:
                    return 200, [dict(parent, subGroups=[child])]
                return (200, [parent]) if not query else None
            if path == base + '/users':
                paged = query.get('first') == ['0'] and query.get('max') == ['100']
                return (200, [user]) if paged else None
            # The provider asks for pages until one is empty.
            if path in members and query in ({'max': ['50'], 'first': ['0']}, {'max': ['50'], 'first': ['50']}):
                return 200, members[path] if query['first'] == ['0'] else []
            if path in {**lists, **details} and not query:
                return 200, lists.get(path, details.get(path))
        return common(method, host, path, query, headers, body)

    def identity(kind, attrs):
        checks = {
            'keycloak_openid_client': lambda: (
                attrs['client_secret'], attrs['access_type'], attrs['valid_redirect_uris'], attrs['pkce_code_challenge_method'],
                attrs['service_account_user_id']) == (
                    None, 'CONFIDENTIAL', ['https://orders.example.test/callback'], 'S256', account),
            'keycloak_openid_client_scope': lambda: (attrs['name'], attrs['gui_order']) == ('orders:read', 4),
            'keycloak_openid_client_default_scopes': lambda: sorted(attrs['default_scopes']) == ['orders:read', 'profile'],
            'keycloak_openid_client_optional_scopes': lambda: attrs['optional_scopes'] == ['offline_access'],
            'keycloak_openid_client_service_account_role': lambda: (
                attrs['client_id'], attrs['role']) == (management, 'view-users'),
            'keycloak_openid_audience_protocol_mapper': lambda: (
                attrs['client_id'], attrs['included_custom_audience']) == (client_id, 'https://orders.example.test'),
            'keycloak_group': lambda: (attrs['parent_id'] or None) == (parent_id if attrs['name'] == 'release' else None),
            'keycloak_group_memberships': lambda: attrs['members'] == ['alex'],
            'keycloak_group_roles': lambda: (attrs['role_ids'], attrs['exhaustive']) == ([role_id], True),
            'keycloak_default_groups': lambda: attrs['group_ids'] == [parent_id],
            'keycloak_role': lambda: attrs['name'] == 'deployer',
            'keycloak_user': lambda: (attrs['email'], attrs['attributes']) == ('alex@example.test', {'team': 'platform'}),
        }
        if not checks[kind]():
            raise RuntimeError(f'incorrect {kind} after refresh')
        return attrs['id']

    expected = {
        'keycloak_openid_client': [client_id],
        'keycloak_openid_client_scope': [scope_id],
        'keycloak_openid_client_default_scopes': ['engineering/' + client_id],
        'keycloak_openid_client_optional_scopes': ['engineering/' + client_id],
        'keycloak_openid_client_service_account_role': [f'{account}/{view_users}'],
        'keycloak_openid_audience_protocol_mapper': [mapper_id],
        'keycloak_group': [parent_id, child_id],
        'keycloak_group_memberships': ['engineering/group-memberships/' + child_id],
        'keycloak_group_roles': ['engineering/' + child_id],
        'keycloak_default_groups': ['engineering/default-groups'],
        'keycloak_role': [role_id],
        'keycloak_user': [user_id],
    }
    discovery = [*lists, base + '/groups', base + '/users', *members]
    config['sensitive'].append(secret)
    config.update(
        # The realm itself carries mail and brute-force settings; leave it out.
        args=[key, '--resources=realms', '--targets=engineering', '--filter=realm=none'],
        strict_exempt={'not-found': 'the filter leaves the realm out with an ID that does not exist'},
        route=route, identity=identity, expected=expected, discovery=discovery,
        reads=[*details, f'{base}/groups/{child_id}/members'])
    return config
