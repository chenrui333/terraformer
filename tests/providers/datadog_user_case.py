# SPDX-License-Identifier: Apache-2.0
"""Import two users with the same name, only one of them with a role. The provider reads both by their ID, never by their handle."""
from datadog_case import datadog_case


def case(key):
    base = '/api/v2/users'
    role = '1e721350-be8a-11e9-a77a-0705486660d0'

    def user(identifier, login, roles):
        handle = f'{login}@example.com'
        return {'id': identifier, 'type': 'users',
                'attributes': {'handle': handle, 'email': handle, 'name': 'Sam Doe', 'verified': True, 'disabled': False, 'status': 'Active'},
                'relationships': {'roles': {'data': [{'id': role, 'type': 'roles'} for role in roles]}}}

    users = [user('6f1b44c0-30b2-11eb-86bc-279f7c1ebaa4', 'admin', [role]), user('7a2c55d1-41c3-11eb-97cd-380a8d2fcbb5', 'guest', [])]
    robot = user('8b3d66e2-52d4-11eb-a8de-491b9e3fdcc6', 'robot', [role])
    robot['attributes']['service_account'] = True  # Another service owns it.
    listed = [*users, robot]
    details = {f"{base}/{item['id']}": item for item in users}

    def get(path, query):
        if path == base:
            return {'data': listed, 'meta': {'page': {'total_count': len(listed), 'total_filtered_count': len(listed)}}}
        return {'data': details[path]} if path in details else None

    result = datadog_case(key, 'user', [item['id'] for item in users], [base], list(details), get)
    route = result['route']

    def answer(method, host, path, *rest, **options):
        if '@' in path:
            return 404, {'errors': ['User not found']}
        return route(method, host, path, *rest, **options)

    def check_hcl(files):
        text = '\n'.join(files.values())
        if robot['id'] in text or role not in text or text.count('email') != 2:
            raise RuntimeError('a user lost its role or email address, or a service account became a user')

    return {**result, 'route': answer, 'other_account': lambda: lambda *args: route(*args, org='def456'), 'check_hcl': check_hcl}
