# SPDX-License-Identifier: Apache-2.0


def datadog_case(key, service, ids, discovery, reads, get, *, validate=None, filters=()):
    api = 'd' * 32
    app = 'a' * 40
    endpoint = 'https://api.datadoghq.eu'

    current = '/api/v2/current_user'

    def route(method, host, path, query, headers, body, *, org='abc123'):
        if host != 'api.datadoghq.eu':
            return None
        if headers.get('DD-API-KEY') != api:
            return 403, {'errors': ['invalid api key']}
        if method == 'GET' and path == '/api/v1/validate' and not query:
            return 200, {'valid': True}
        if headers.get('DD-APPLICATION-KEY') != app:
            return 403, {'errors': ['invalid application key']}
        if method == 'GET' and path == current and not query:
            return 200, {'data': {'type': 'users', 'id': 'fixture-user',
                                  'relationships': {'org': {'data': {'id': org, 'type': 'orgs'}}}}}
        if method == 'POST' and validate and not query:
            return validate(path, body)
        if method != 'GET':
            return None
        result = get(path, query)
        return (200, result) if result is not None else None

    return dict(args=[key, f'--resources={service}', *filters], hosts=['api.datadoghq.eu'],
                env={'DATADOG_API_KEY': api, 'DATADOG_APP_KEY': app, 'DATADOG_HOST': endpoint,
                     'DD_API_KEY': api, 'DD_APP_KEY': app, 'DD_HOST': endpoint},
                sensitive=[api, app], expected={f'datadog_{service}': ids},
                route=route, discovery=[*discovery, current], reads=reads,
                other_account=lambda: lambda *args: route(*args, org='def456'))


def case(key):
    role_id = '1e721350-be8a-11e9-a77a-0705486660d0'
    base = '/api/v2/roles'
    role = {'id': role_id, 'type': 'roles', 'attributes': {'name': 'Qualification', 'user_count': 0},
            'relationships': {'permissions': {'data': []}}}

    def get(path, query):
        if path == '/api/v2/permissions':
            return {'data': []}
        if path == base:
            return {'data': [role], 'meta': {'page': {'total_count': 1, 'total_filtered_count': 1}}}
        if path == base + '/' + role_id:
            return {'data': role}
        return None

    return datadog_case(key, 'role', [role_id], [base], [base + '/' + role_id], get)
