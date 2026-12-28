# SPDX-License-Identifier: Apache-2.0
"""Certificates, which the provider finds by name, and two that share a name."""


def case(key):
    token = 'fixture-digitalocean-token-only'
    api, base = 'api.digitalocean.com', '/v2/certificates'

    def certificate(number, name, kind, domains):
        return {'id': f'{number:08d}-bb95-49bc-8021-3afd67a210bf', 'name': name, 'type': kind, 'state': 'verified',
                'dns_names': domains, 'not_after': '2027-02-22T00:23:00Z', 'sha1_fingerprint': f'{number:040x}',
                'created_at': '2025-02-08T16:02:37Z'}

    certificates = [certificate(1, 'web', 'lets_encrypt', ['www.example.com', 'example.com']),
                    certificate(2, 'shop', 'custom', ['shop.example.com']),
                    certificate(3, 'shared', 'custom', ['a.example.com']),
                    certificate(4, 'shared', 'custom', ['b.example.com'])]
    names = ['web', 'shop']

    # Discovery lists all certificates. The provider lists by name.
    def request_name(host, path, query):
        return path + ''.join(f'?name={name}' for name in query.get('name', []))

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != 'Bearer ' + token:
            return 401, {'message': 'unauthorized'}
        # A read by UUID gets no answer: the provider must never send one.
        if path != base:
            return None
        found = [c for c in certificates if query.get('name', [c['name']]) == [c['name']]]
        return 200, {'certificates': found, 'links': {}, 'meta': {'total': len(found)}}

    return dict(args=[key, '--resources=certificate'], hosts=[api], env={'DIGITALOCEAN_TOKEN': token}, sensitive=[token],
                route=route, expected={'digitalocean_certificate': names}, request_name=request_name,
                discovery=[base], reads=[f'{base}?name={name}' for name in names],
                identity=lambda kind, attrs: attrs['name'], imports={('digitalocean_certificate', name): name for name in names},
                outcome={('unsupported', 'digitalocean_certificate'): 2})
