# SPDX-License-Identifier: Apache-2.0
"""Only mount metadata and a selected role definition, never credentials or KV data."""
from vault_case import vault_case


def case(key):
    mounts = {
        'sys/': {'type': 'system'}, 'identity/': {'type': 'ns_identity'},
        'cubbyhole/': {'type': 'ns_cubbyhole'}, 'agent-registry/': {'type': 'agent_registry'},
        'team/kv/': {'type': 'kv', 'options': {'version': '2'}, 'description': 'literal ${example.name}',
                     'config': {'default_lease_ttl': 600, 'max_lease_ttl': 3600}},
        'team/pki/': {'type': 'pki'}, 'unselected/': {'type': 'pki'},
        'directory/': {'type': 'ad'}, 'queues/': {'type': 'rabbitmq'},
        'team/aws/': {'type': 'aws'}, 'other/aws/': {'type': 'aws'},
    }
    # Explicit engine selectors reserve all matching mounts, even the filtered-out PKI mount.
    paths = ['directory', 'other/aws', 'queues', 'team/aws', 'team/kv', 'team/pki']
    details = {'/v1/sys/mounts/' + path: mounts[path + '/'] for path in paths}
    details['/v1/team/aws/roles/deploy'] = {
        'credential_type': 'iam_user', 'user_path': '/team/',
        'policy_document': '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"s3:GetObject",'
                           '"Resource":"arn:aws:s3:::example/${aws:PrincipalTag/team-name}/*"}]}',
    }
    return vault_case(key, 'mount,pki_secret_backend,ad_secret_backend,rabbitmq_secret_backend,aws_secret_backend_role',
                      indexes={'/v1/sys/mounts': mounts},
                      collections={'/v1/team/aws/roles': ['deploy', 'unselected']}, details=details,
                      filters=['--filter=pki_secret_backend=team/pki',
                               '--filter=aws_secret_backend_role=team/aws/roles/deploy'],
                      expected={'vault_mount': paths, 'vault_aws_secret_backend_role': ['team/aws/roles/deploy']})
