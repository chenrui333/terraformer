# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-digitalocean-token-only'
    api = 'api.digitalocean.com'
    vpc_id = 'a23a9bb5-174f-42a4-a0a7-fdbcbbee7491'
    vpc = dict(id=vpc_id, urn='do:vpc:' + vpc_id, name='fixture-net', region='nyc3',
               description='Qualification', ip_range='10.42.0.0/20', default=False,
               created_at='2025-01-01T00:00:00Z')
    # The tag read dereferences every resource counter, including unused types.
    counts = dict(count=0, droplets={'count': 0}, images={'count': 0}, volumes={'count': 0},
                  volume_snapshots={'count': 0}, databases={'count': 0})
    tags = [dict(name=name, resources=counts) for name in ('unselected', 'fixture-tag')]
    tags_url = 'https://' + api + '/v2/tags?page='

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != 'Bearer ' + token:
            return 401, {'message': 'unauthorized'}
        if path == '/v2/vpcs':
            return 200, {'vpcs': [vpc], 'meta': {'total': 1}}
        if path == '/v2/vpcs/' + vpc_id:
            return 200, {'vpc': vpc}
        if path == '/v2/tags':
            page = query.get('page', ['1'])
            if page == ['1']:
                return 200, {'tags': [tags[0]], 'links': {'pages': {'next': tags_url + '2'}}, 'meta': {'total': 2}}
            if page == ['2']:
                return 200, {'tags': [tags[1]], 'links': {'pages': {'prev': tags_url + '1'}}, 'meta': {'total': 2}}
        for tag in tags:
            if path == '/v2/tags/' + tag['name']:
                return 200, {'tag': tag}
        return None

    return dict(args=[key, '--resources=tag,vpc', '--filter=tag=fixture-tag'], hosts=[api],
                env={'DIGITALOCEAN_TOKEN': token}, sensitive=[token], route=route,
                expected={'digitalocean_tag': ['fixture-tag'], 'digitalocean_vpc': [vpc_id]},
                discovery=['/v2/tags', '/v2/vpcs'], reads=['/v2/tags/fixture-tag', '/v2/vpcs/' + vpc_id])
