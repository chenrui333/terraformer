# SPDX-License-Identifier: Apache-2.0
"""Role definitions for signing and dynamic credentials, plus identity groups and entities."""
from vault_case import vault_case


def case(key):
    mounts = {
        'sys/': {'type': 'system'}, 'identity/': {'type': 'identity'}, 'cubbyhole/': {'type': 'cubbyhole'},
        'team/ssh/': {'type': 'ssh'}, 'team/pki/': {'type': 'pki'}, 'databases/': {'type': 'database'},
        'mesh/': {'type': 'consul'}, 'queues/': {'type': 'rabbitmq'},
    }
    auth = {'token/': {'type': 'token'}, 'ci/jwt/': {'type': 'jwt'}, 'team/login/': {'type': 'approle'}}
    entity = '20000000-0000-4000-8000-000000000001'
    login = '20000000-0000-4000-8000-000000000002'
    internal = '30000000-0000-4000-8000-000000000001'
    external = '30000000-0000-4000-8000-000000000002'
    pki = {name: [] for name in (
        'allowed_domains allowed_other_sans allowed_serial_numbers allowed_uri_sans allowed_user_ids cn_validations '
        'country ext_key_usage ext_key_usage_oids key_usage locality organization ou policy_identifiers postal_code '
        'province street_address').split()}
    pki.update({name: False for name in (
        'allow_any_name allow_bare_domains allow_glob_domains allow_subdomains allowed_domains_template '
        'allowed_uri_sans_template basic_constraints_valid_for_non_ca code_signing_flag email_protection_flag '
        'generate_lease no_store no_store_metadata use_pss').split()})
    pki.update({name: True for name in (
        'allow_ip_sans allow_localhost allow_wildcard_certificates client_flag enforce_hostnames require_cn '
        'server_flag use_csr_common_name use_csr_sans').split()})
    pki.update(allowed_domains=['service.example.test'], allow_subdomains=True, allow_localhost=False,
               key_usage=['DigitalSignature', 'KeyAgreement'], cn_validations=['email', 'hostname'],
               organization=['Example'], key_type='ec', key_bits=256, signature_bits=0, ttl=86400, max_ttl=259200,
               not_before_duration=30, not_after='', issuer_ref='default', serial_number_source='')
    create = 'CREATE ROLE "{{name}}" LOGIN PASSWORD \'{{password}}\' VALID UNTIL \'{{expiration}}\'; -- ${literal}'
    details = {
        '/v1/team/ssh/roles/operators': {
            'key_type': 'ca', 'allow_user_certificates': True, 'allow_host_certificates': False,
            'allow_bare_domains': False, 'allow_subdomains': False, 'allow_user_key_ids': False,
            'allowed_users': 'ops,deploy', 'allowed_users_template': False, 'default_user': 'ops',
            'default_user_template': False, 'allowed_domains': '', 'allowed_domains_template': False,
            'allowed_extensions': 'permit-pty,permit-port-forwarding', 'allowed_critical_options': '',
            'default_extensions': {'permit-pty': ''}, 'default_extensions_template': False,
            'default_critical_options': {}, 'allowed_user_key_lengths': {'ed25519': [0], 'rsa': [3072, 4096]},
            'algorithm_signer': 'rsa-sha2-256', 'key_id_format': '', 'ttl': 1800, 'max_ttl': 7200,
            'not_before_duration': 30, 'allow_empty_principals': False,
        },
        '/v1/team/pki/roles/web': pki,
        '/v1/databases/roles/reader': {
            'db_name': 'orders', 'creation_statements': [create], 'revocation_statements': ['DROP ROLE "{{name}}"'],
            'rollback_statements': [], 'renew_statements': [], 'default_ttl': 3600, 'max_ttl': 14400,
            'credential_type': 'password', 'credential_config': None,
        },
        '/v1/mesh/roles/catalog': {
            'consul_policies': ['catalog-read'], 'consul_roles': [], 'service_identities': ['web:dc1'],
            'node_identities': [], 'consul_namespace': '', 'partition': '', 'ttl': 600, 'max_ttl': 1200, 'local': True,
        },
        '/v1/queues/roles/consumer': {
            'tags': 'monitoring', 'vhosts': {'/': {'configure': '', 'read': 'orders\\..*', 'write': ''}},
            'vhost_topics': {'/': {'amq.topic': {'read': 'orders.*', 'write': ''}}},
        },
        '/v1/auth/ci/jwt/role/publish': {
            'role_type': 'jwt', 'user_claim': 'sub', 'bound_audiences': ['vault.example.test'], 'bound_subject': '',
            'bound_claims_type': 'glob', 'bound_claims': {'ref': 'refs/heads/release/*', 'environment': ['prod', 'stage']},
            'claim_mappings': {'actor': 'actor'}, 'groups_claim': '', 'allowed_redirect_uris': None, 'oidc_scopes': None,
            'clock_skew_leeway': 0, 'expiration_leeway': 0, 'not_before_leeway': 0, 'verbose_oidc_logging': False,
            'user_claim_json_pointer': False, 'max_age': 0, 'token_policies': ['publish'], 'token_ttl': 600,
            'token_max_ttl': 900, 'token_period': 0, 'token_explicit_max_ttl': 0, 'token_num_uses': 0,
            'token_no_default_policy': True, 'token_bound_cidrs': [], 'token_type': 'default',
        },
        '/v1/identity/entity/id/' + entity: {
            'id': entity, 'name': 'release-bot', 'metadata': {'team': 'platform'}, 'disabled': False,
            'policies': ['publish'], 'aliases': [{'id': 'alias', 'name': 'release-bot', 'mount_accessor': 'auth_jwt_1'}],
        },
        '/v1/identity/group/id/' + internal: {
            'id': internal, 'name': 'release', 'type': 'internal', 'metadata': None, 'policies': ['publish', 'read'],
            'member_entity_ids': [entity], 'member_group_ids': [],
        },
        '/v1/identity/group/id/' + external: {
            'id': external, 'name': 'directory-admins', 'type': 'external', 'metadata': {'source': 'ldap'},
            'policies': ['admin'], 'member_entity_ids': [login], 'member_group_ids': [],
        },
    }
    collections = {
        '/v1/team/ssh/roles': ['operators'], '/v1/team/pki/roles': ['web'], '/v1/databases/roles': ['reader'],
        '/v1/mesh/roles': ['catalog'], '/v1/queues/roles': ['consumer'], '/v1/auth/ci/jwt/role': ['publish'],
        '/v1/identity/entity/id': {'keys': [entity, login], 'key_info': {
            entity: {'name': 'release-bot'}, login: {'name': 'entity_0f1e2d3c'}}},
        '/v1/identity/group/id': {'keys': [internal, external], 'key_info': {
            internal: {'name': 'release'}, external: {'name': 'directory-admins'}}},
    }
    expected = {
        'vault_ssh_secret_backend_role': ['team/ssh/roles/operators'],
        'vault_pki_secret_backend_role': ['team/pki/roles/web'],
        'vault_database_secret_backend_role': ['databases/roles/reader'],
        'vault_consul_secret_backend_role': ['mesh/roles/catalog'],
        'vault_rabbitmq_secret_backend_role': ['queues/roles/consumer'],
        'vault_jwt_auth_backend_role': ['auth/ci/jwt/role/publish'],
        'vault_identity_entity': [entity],
        'vault_identity_group': [internal, external],
    }

    def identity(kind, attrs):
        checks = {
            'vault_ssh_secret_backend_role': lambda: (
                attrs['default_extensions'], attrs['ttl'], sorted(c['type'] for c in attrs['allowed_user_key_config'])
            ) == ({'permit-pty': ''}, '1800', ['ed25519', 'rsa']),
            'vault_pki_secret_backend_role': lambda: (
                attrs['allowed_domains'], attrs['key_type'], attrs['key_bits'], attrs['allow_localhost'],
                attrs['max_ttl']) == (['service.example.test'], 'ec', 256, False, '259200'),
            'vault_database_secret_backend_role': lambda: (
                attrs['creation_statements'], attrs['max_ttl']) == ([create], 14400),
            'vault_consul_secret_backend_role': lambda: (
                attrs['consul_policies'], attrs['service_identities'], attrs['local']) == (['catalog-read'], ['web:dc1'], True),
            'vault_rabbitmq_secret_backend_role': lambda: attrs['vhost'] == [
                {'host': '/', 'configure': '', 'read': 'orders\\..*', 'write': ''}],
            'vault_jwt_auth_backend_role': lambda: (
                attrs['bound_claims'], attrs['token_policies']) == (
                    {'ref': 'refs/heads/release/*', 'environment': 'prod,stage'}, ['publish']),
            'vault_identity_entity': lambda: (attrs['metadata'], attrs['policies']) == ({'team': 'platform'}, ['publish']),
            'vault_identity_group': lambda: attrs['type'] == ('internal' if attrs['id'] == internal else 'external'),
        }
        if not checks[kind]():
            raise RuntimeError(f'incorrect {kind} after refresh: {attrs}')
        return attrs['id']

    config = vault_case(key, ','.join(kind.removeprefix('vault_') for kind in expected),
                        indexes={'/v1/sys/mounts': mounts, '/v1/sys/auth': auth}, collections=collections,
                        details=details, expected=expected, individually=collections)
    return {**config, 'identity': identity}
