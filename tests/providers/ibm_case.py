# SPDX-License-Identifier: Apache-2.0

from base64 import urlsafe_b64encode
import json
from urllib.parse import parse_qs


def case(key):
    region = 'us-east'
    iam = 'iam.cloud.ibm.com'
    vpc = f'{region}.iaas.cloud.ibm.com'
    api_key = 'synthetic-ibm-qualification-key'

    # The plugin decodes IAM account claims during provider configuration.
    def segment(data):
        return urlsafe_b64encode(json.dumps(data).encode()).decode().rstrip('=')

    claims = {'iss': f'https://{iam}/identity', 'id': 'fixture-user', 'account': {'bss': 'a' * 32},
              'iat': 1704067200, 'exp': 4070908800}
    token = '.'.join([segment({'alg': 'RS256', 'typ': 'JWT'}), segment(claims), segment('fixture')])
    collections = {}
    details = {}
    expected = {}
    for family, prefix in [('ike', '1'), ('ipsec', '2')]:
        path = f'/v1/{family}_policies'
        policies = []
        for i, variant in enumerate(('single', 'multiple'), 1):
            policy_id = f'r014-{prefix}0000000-0000-4000-8000-00000000000{i}'
            href = f'https://{vpc}{path}/{policy_id}'
            policy = {
                'id': policy_id, 'name': f'{family}-{variant}', 'resource_type': f'{family}_policy',
                'href': href, 'created_at': '2025-01-01T00:00:00Z', 'connections': [],
                'resource_group': {'id': 'b' * 32, 'name': 'inventory'}, 'key_lifetime': 3600,
                'authentication_algorithm': 'sha256' if i == 1 else 'multiple',
                'authentication_algorithms': ['sha256', 'sha384'][:i],
                'encryption_algorithm': 'aes256' if i == 1 else 'multiple',
                'encryption_algorithms': ['aes256', 'aes128'][:i],
            }
            if family == 'ike':
                policy.update(ike_version=2, negotiation_mode='main', dh_group=14 if i == 1 else 65535,
                              dh_groups=[14, 19][:i])
            else:
                policy.update(encapsulation_mode='tunnel', transform_protocol='esp',
                              pfs='group_14' if i == 1 else 'multiple', pfs_groups=['group_14', 'group_19'][:i])
            policies.append(policy)
            details[f'{path}/{policy_id}'] = policy
        collections[path] = policies
        expected[f'ibm_is_{family}_policy'] = [policy['id'] for policy in policies]

    def route(method, host, path, query, headers, body):
        if host == iam and method == 'POST' and path == '/identity/token':
            if parse_qs(body).get(b'apikey') != [api_key.encode()]:
                return None
            return 200, {'access_token': token, 'token_type': 'Bearer', 'expires_in': 3600,
                         'expiration': claims['exp']}
        if host != vpc or method != 'GET' or headers.get('Authorization') != f'Bearer {token}':
            return None
        if path in collections:
            policies = collections[path]
            field = path.rsplit('/', 1)[1]
            if 'start' not in query:
                return 200, {field: policies[:1], 'next': {'href': f'https://{vpc}{path}?start=second'}}
            if query['start'] == ['second']:
                return 200, {field: policies[1:]}
        if path in details:
            return 200, details[path]
        return None

    return {
        'args': [key, f'--region={region}', '--resources=' + ','.join(expected)],
        'env': {'IC_API_KEY': api_key},
        'hosts': [iam, vpc],
        'sensitive': [api_key, token],
        'discovery': list(collections),
        'reads': list(details),
        'expected': expected,
        'route': route,
    }
