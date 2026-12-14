# SPDX-License-Identifier: Apache-2.0


def case(key):
    api = 'd' * 32
    app = 'a' * 40
    endpoint = 'https://api.datadoghq.eu'
    role_id = '1e721350-be8a-11e9-a77a-0705486660d0'
    base = '/api/v2/roles'
    role = {'id': role_id, 'type': 'roles', 'attributes': {'name': 'Qualification', 'user_count': 0},
            'relationships': {'permissions': {'data': []}}}

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != 'api.datadoghq.eu':
            return None
        if headers.get('DD-API-KEY') != api:
            return 403, {'errors': ['invalid api key']}
        if path == '/api/v1/validate':
            return 200, {'valid': True}
        if headers.get('DD-APPLICATION-KEY') != app:
            return 403, {'errors': ['invalid application key']}
        if path == '/api/v2/permissions':
            return 200, {'data': []}
        if path == base:
            return 200, {'data': [role], 'meta': {'page': {'total_count': 1, 'total_filtered_count': 1}}}
        if path == base + '/' + role_id:
            return 200, {'data': role}
        return None

    return dict(args=[key, '--resources=role'], hosts=['api.datadoghq.eu'],
                env={'DATADOG_API_KEY': api, 'DATADOG_APP_KEY': app, 'DATADOG_HOST': endpoint,
                     'DD_API_KEY': api, 'DD_APP_KEY': app, 'DD_HOST': endpoint},
                sensitive=[api, app], expected={'datadog_role': [role_id]},
                route=route, discovery=[base], reads=[base + '/' + role_id])
