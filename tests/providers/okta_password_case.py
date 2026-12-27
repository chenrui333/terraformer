# SPDX-License-Identifier: Apache-2.0
"""Password policies without a limit for repeated characters."""
from okta_case import case as group_case


def case(key):
    fixture = group_case(key)
    groups = fixture['route']
    base = '/api/v1/policies'
    factors = {
        'okta_email': {'status': 'ACTIVE', 'properties': {'recoveryToken': {'tokenLifetimeMinutes': 60}}},
        'okta_sms': {'status': 'INACTIVE'}, 'okta_call': {'status': 'INACTIVE'},
        'recovery_question': {'status': 'ACTIVE', 'properties': {'complexity': {'minLength': 4}}}}

    def policy(ident, name, system):
        return {'id': ident, 'type': 'PASSWORD', 'name': name, 'description': f'{name} rules', 'status': 'ACTIVE', 'priority': 1,
                'system': system, 'conditions': {'people': {'groups': {'include': fixture['expected']['okta_group'][:1]}},
                                                 'authProvider': {'provider': 'OKTA'}},
                'settings': {'password': {
                    'complexity': {'minLength': 12, 'minLowerCase': 1, 'minUpperCase': 1, 'minNumber': 1, 'minSymbol': 0,
                                   'excludeUsername': True, 'dictionary': {'common': {'exclude': True}}, 'excludeAttributes': []},
                    'age': {'maxAgeDays': 0, 'expireWarnDays': 0, 'minAgeMinutes': 0, 'historyCount': 4},
                    'lockout': {'maxAttempts': 10, 'autoUnlockMinutes': 0, 'showLockoutFailures': False,
                                'userLockoutNotificationChannels': []}},
                    'recovery': {'factors': factors}, 'delegation': {'options': {'skipUnlock': False}}}}

    policies = [policy('00pfixture0000000011', 'Staff', False), policy('00pfixture0000000012', 'Default Policy', True)]
    details = {f"{base}/{p['id']}": p for p in policies}

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host not in fixture['hosts']:
            return None
        if path == '/.well-known/okta-organization':
            return 200, {'id': '00ofixture0000000001', 'pipeline': 'v1'}
        if headers.get('Authorization') != 'SSWS ' + fixture['env']['OKTA_API_TOKEN']:
            return None
        if path == base and query.get('type') == ['PASSWORD']:
            return 200, policies
        return (200, details[path]) if path in details else groups(method, host, path, query, headers, body)

    return {**fixture, 'args': [key, '--resources=okta_policy_password'], 'route': route, 'discovery': [base], 'reads': list(details),
            'expected': {'okta_policy_password': [policies[0]['id']], 'okta_policy_password_default': [policies[1]['id']]}}
