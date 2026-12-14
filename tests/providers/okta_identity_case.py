# SPDX-License-Identifier: Apache-2.0

from okta_case import case as group_case


def case(key):
    fixture = group_case(key)
    groups = fixture['route']
    policy_path = '/api/v1/policies'
    type_path = '/api/v1/meta/types/user'
    policy = {
        'id': '00pfixture0000000001', 'type': 'OKTA_SIGN_ON', 'status': 'ACTIVE',
        'name': 'Staff access', 'description': 'Staff sign-on policy', 'priority': 1, 'system': False,
        'conditions': {'people': {'groups': {'include': fixture['expected']['okta_group']}}},
    }
    user_type = {
        'id': 'otyfixture0000000001', 'name': 'contractor', 'displayName': 'Contractor',
        'description': 'External staff', 'default': False,
    }
    details = {f"{policy_path}/{policy['id']}": policy, f"{type_path}/{user_type['id']}": user_type}

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host not in fixture['hosts']:
            return None
        if headers.get('Authorization') != 'SSWS ' + fixture['env']['OKTA_API_TOKEN']:
            return None
        if path == policy_path and query.get('type') == ['OKTA_SIGN_ON']:
            return 200, [policy]
        if path == type_path:
            return 200, [user_type]
        if path in details:
            return 200, details[path]
        return groups(method, host, path, query, headers, body)

    fixture['args'] = [key, '--resources=okta_group,okta_user_type,okta_policy_signon']
    fixture['route'] = route
    fixture['discovery'].extend([policy_path, type_path])
    fixture['reads'].extend(details)
    fixture['expected'].update(okta_user_type=[user_type['id']], okta_policy_signon=[policy['id']])
    return fixture
