# SPDX-License-Identifier: Apache-2.0

from okta_case import case as group_case


def case(key):
    fixture = group_case(key)
    groups = fixture['route']
    server = {
        'id': 'ausfixture0000000001', 'name': 'Inventory', 'description': 'Inventory API',
        'audiences': ['api://inventory'], 'status': 'ACTIVE', 'issuerMode': 'ORG_URL',
        'issuer': f"https://{fixture['hosts'][0]}/oauth2/ausfixture0000000001",
        'credentials': {'signing': {'rotationMode': 'AUTO', 'kid': 'fixture-key-id'}},
    }
    servers = '/api/v1/authorizationServers'
    resources = {
        'okta_auth_server': (servers, server),
        'okta_auth_server_policy': (f"{servers}/{server['id']}/policies", {
            'id': '00pfixture0000000002', 'name': 'Inventory clients', 'description': 'Inventory access',
            'type': 'RESOURCE_ACCESS', 'status': 'ACTIVE', 'priority': 1, 'system': False,
            'conditions': {'clients': {'include': ['ALL_CLIENTS']}},
        }),
        'okta_group_rule': ('/api/v1/groups/rules', {
            'id': '0prfixture0000000001', 'name': 'Assign editors', 'type': 'group_rule', 'status': 'INACTIVE',
            'conditions': {'expression': {'type': 'urn:okta:expression:1.0', 'value': 'user.department == "Editorial"'},
                           'people': {'users': {'exclude': []}}},
            'actions': {'assignUserToGroups': {'groupIds': fixture['expected']['okta_group'][:1]}},
        }),
        'okta_trusted_origin': ('/api/v1/trustedOrigins', {
            'id': 'tosfixture0000000001', 'name': 'Inventory portal', 'status': 'ACTIVE',
            'origin': 'https://inventory.example.test', 'scopes': [{'type': 'CORS'}, {'type': 'REDIRECT'}],
            'created': '2025-01-01T00:00:00Z', 'lastUpdated': '2025-01-02T00:00:00Z',
        }),
        'okta_app_bookmark': ('/api/v1/apps', {
            'id': '0oafixture0000000001', 'name': 'bookmark', 'label': 'Inventory',
            'signOnMode': 'BOOKMARK', 'status': 'ACTIVE',
            'settings': {'app': {'url': 'https://inventory.example.test', 'requestIntegration': False}},
            'visibility': {'autoSubmitToolbar': False, 'hide': {'iOS': False, 'web': False}},
            'accessibility': {'selfService': False, 'errorRedirectUrl': None},
        }),
    }
    collections = {path: [item] for path, item in resources.values()}
    details = {f"{path}/{item['id']}": item for path, item in resources.values()}

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host not in fixture['hosts']:
            return None
        if path == '/.well-known/okta-organization':
            return 200, {'id': '00ofixture0000000001', 'pipeline': 'v1'}
        if headers.get('Authorization') != 'SSWS ' + fixture['env']['OKTA_API_TOKEN']:
            return None
        if path in collections:
            return 200, collections[path]
        if path in details:
            return 200, details[path]
        return groups(method, host, path, query, headers, body)

    fixture['expected'].update({name: [item['id']] for name, (_, item) in resources.items()})
    fixture['args'] = [key, '--resources=' + ','.join(fixture['expected'])]
    fixture['discovery'].extend(collections)
    fixture['reads'].extend(details)
    fixture['route'] = route
    return fixture
