# SPDX-License-Identifier: Apache-2.0

from vault_case import vault_case


def case(key):
    role_id = 'fixture-login-role-id-not-for-output'
    mounts = {
        'directory/staff/': {'type': 'ldap'},
        'sso/': {'type': 'okta'},
        # The Okta importer cannot represent nested mount paths.
        'nested/sso/': {'type': 'okta'},
        'token/': {'type': 'token'},
        'team/login/': {'type': 'approle'},
        'unselected/': {'type': 'approle'},
        'cluster/workloads/': {'type': 'kubernetes'},
        'team/github/': {'type': 'github', 'description': 'Team access', 'accessor': 'auth_github_1234'},
    }
    collections = {
        '/v1/auth/directory/staff/groups': ['readers', 'editors', 'DOMAIN\\ops', 'C# 100%'],
        '/v1/auth/directory/staff/users': ['operator', 'DOMAIN\\operator'],
        '/v1/auth/sso/groups': ['readers'],
        '/v1/auth/token/roles': ['operators'],
        '/v1/auth/team/login/role': ['deploy', 'unselected'],
        '/v1/auth/cluster/workloads/role': ['deploy'],
    }
    details = {
        '/v1/auth/directory/staff/groups/readers': {'policies': ['read']},
        '/v1/auth/directory/staff/groups/DOMAIN\\ops': {'policies': ['read']},
        '/v1/auth/directory/staff/groups/C# 100%': {'policies': ['read']},
        '/v1/auth/directory/staff/users/DOMAIN\\operator': {'groups': 'DOMAIN\\ops', 'policies': ['audit']},
        '/v1/auth/directory/staff/groups/editors': {'policies': ['write', 'read']},
        '/v1/auth/directory/staff/users/operator': {'groups': 'readers,editors', 'policies': ['audit']},
        '/v1/auth/sso/groups/readers': {'policies': ['read']},
        '/v1/auth/token/roles/operators': {
            'allowed_policies': ['read'], 'disallowed_policies': ['admin'], 'renewable': False,
            'orphan': True, 'token_type': 'default-service', 'token_period': 3600, 'token_ttl': 0,
        },
        '/v1/auth/team/login/role/deploy': {
            'bind_secret_id': True, 'secret_id_num_uses': 1, 'secret_id_ttl': 900,
            'token_policies': ['deploy'], 'token_ttl': 600, 'token_type': 'default',
        },
        '/v1/auth/team/login/role/deploy/role-id': {'role_id': role_id},
        '/v1/auth/cluster/workloads/role/deploy': {
            'bound_service_account_names': ['publisher'], 'bound_service_account_namespaces': ['build'],
            'audience': 'vault', 'token_policies': ['deploy'], 'token_type': 'default', 'token_ttl': 300,
        },
        '/v1/sys/mounts/auth/team/github': mounts['team/github/'],
        '/v1/auth/team/github/config': {'organization': 'example', 'organization_id': 1234,
                                       'token_type': 'default', 'token_policies': ['read']},
        '/v1/sys/mounts/auth/team/github/tune': {
            'default_lease_ttl': 3600, 'max_lease_ttl': 7200, 'token_type': 'default-service',
        },
    }
    expected = {
        'vault_ldap_auth_backend_group': ['auth/directory/staff/groups/C# 100%',
                                          'auth/directory/staff/groups/DOMAIN\\ops',
                                          'auth/directory/staff/groups/editors',
                                          'auth/directory/staff/groups/readers'],
        'vault_ldap_auth_backend_user': ['auth/directory/staff/users/DOMAIN\\operator',
                                         'auth/directory/staff/users/operator'],
        'vault_okta_auth_backend_group': ['sso/readers'],
        'vault_token_auth_backend_role': ['auth/token/roles/operators'],
        'vault_approle_auth_backend_role': ['auth/team/login/role/deploy'],
        'vault_kubernetes_auth_backend_role': ['auth/cluster/workloads/role/deploy'],
        'vault_github_auth_backend': ['team/github'],
    }
    return vault_case(key, ','.join(kind.removeprefix('vault_') for kind in expected),
                      indexes={'/v1/sys/auth': mounts}, collections=collections, details=details,
                      filters=['--filter=approle_auth_backend_role=auth/team/login/role/deploy'],
                      expected=expected, sensitive=[role_id])
