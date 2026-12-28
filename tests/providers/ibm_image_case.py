# SPDX-License-Identifier: Apache-2.0
"""An account's own image, without the public images of IBM."""
from ibm_case import case as policies


def case(key):
    fixture = policies(key)
    iam, vpc = fixture['hosts']
    search, tags = 'api.global-search-tagging.cloud.ibm.com', 'tags.global-search-tagging.cloud.ibm.com'
    base, token = fixture['route'], fixture['sensitive'][1]
    collection = '/v1/images'
    image_id = 'r014-30000000-0000-4000-8000-000000000001'
    crn = f'crn:v1:bluemix:public:is:us-east:a/{"a" * 32}::image:{image_id}'
    detail = f'{collection}/{image_id}'
    image = {
        'id': image_id, 'name': 'golden', 'crn': crn, 'href': f'https://{vpc}{detail}', 'visibility': 'private', 'status': 'available',
        'created_at': '2025-01-01T00:00:00Z', 'encryption': 'none', 'minimum_provisioned_size': 100, 'resource_type': 'image',
        'file': {'size': 10, 'checksums': {'sha256': 'c' * 64}}, 'resource_group': {'id': 'b' * 32, 'name': 'inventory'},
        'operating_system': {'name': 'debian-12-amd64', 'family': 'Debian', 'vendor': 'Debian', 'architecture': 'amd64', 'version': '12',
                             'display_name': 'Debian 12', 'dedicated_host_only': False, 'href': f'https://{vpc}/v1/operating_systems/debian-12-amd64'},
        'user_data_format': 'cloud_init', 'status_reasons': [], 'owner_type': 'user'}
    public = {**image, 'id': 'r014-40000000-0000-4000-8000-000000000002', 'name': 'ibm-debian-12', 'visibility': 'public'}

    def route(method, host, path, query, headers, body):
        if (host, path) == (vpc, collection) and headers.get('Authorization') == f'Bearer {token}':
            return 200, {'images': [image] if query.get('visibility') == ['private'] else [public, image], 'limit': 50}
        if (method, host, path) == ('GET', vpc, detail) and headers.get('Authorization') == f'Bearer {token}':
            return 200, image
        if (method, host, path) == ('POST', search, '/v3/resources/search') and crn.encode() in body:
            return 200, {'items': [{'crn': crn, 'tags': ['environment:prod'], 'access_tags': []}]}
        if (method, host, path) == ('GET', tags, '/v3/tags') and query.get('tag_type') == ['access']:
            return 200, {'total_count': 0, 'offset': 0, 'limit': 100, 'items': []}
        return base(method, host, path, query, headers, body)

    return dict(fixture, args=[key, '--region=us-east', '--resources=ibm_is_image'], hosts=[iam, vpc, search, tags], route=route,
                discovery=[collection], reads=[detail], expected={'ibm_is_image': [image_id]})
