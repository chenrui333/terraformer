# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-linode-token-only'
    api = 'api.linode.com'
    domain = dict(id=123, domain='fixture.example.test', type='master', status='active',
                  soa_email='dns@example.test', description='Qualification', ttl_sec=3600,
                  refresh_sec=7200, retry_sec=300, expire_sec=604800, master_ips=[], axfr_ips=[], tags=[])
    records = [dict(id=456, type='A', name='www', target='192.0.2.10', ttl_sec=300),
               dict(id=457, type='AAAA', name='www', target='2001:db8::10', ttl_sec=300)]
    base = '/v4/domains/123'

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != 'Bearer ' + token:
            return 401, {'errors': [{'reason': 'unauthorized'}]}
        if path == '/v4/linode/types':
            return 200, dict(data=[], page=1, pages=1, results=0)
        if path == '/v4/domains':
            return 200, dict(data=[domain], page=1, pages=1, results=1)
        if path == base:
            return 200, domain
        for page, record in enumerate(records, 1):
            if path == base + '/records' and query.get('page') == [str(page)]:
                return 200, dict(data=[record], page=page, pages=2, results=2)
            if path == base + '/records/' + str(record['id']):
                return 200, record
        return None

    # The provider stores only the record ID; each read also needs the seeded domain_id.
    return dict(args=[key, '--resources=domain'], hosts=[api], env={'LINODE_TOKEN': token},
                sensitive=[token], route=route, discovery=['/v4/domains', base + '/records'],
                reads=[base, base + '/records/456', base + '/records/457'],
                expected={'linode_domain': ['123'], 'linode_domain_record': ['456', '457']})
