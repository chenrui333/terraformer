# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-honeycomb-key'
    api = 'api.honeycomb.io'
    slug = 'platform-requests'
    dataset = {'name': 'Platform Requests', 'slug': slug, 'description': 'Request traces',
               'expand_json_depth': 2, 'settings': {'delete_protected': True},
               'created_at': '2025-01-01T00:00:00Z', 'last_written_at': '2025-01-02T00:00:00Z'}
    base = '/1/datasets'
    detail = base + '/' + slug

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('X-Honeycomb-Team') != token:
            return 403, {'error': 'invalid key'}
        if path == '/1/auth':
            return 200, {'team': {'name': 'Platform', 'slug': 'platform'},
                         'environment': {'name': 'Qualification', 'slug': 'qualification'}}
        if path == base:
            return 200, [dataset]
        if path == detail:
            return 200, dataset
        return None

    return dict(args=[key, '--resources=dataset'], hosts=[api], env={'HONEYCOMB_API_KEY': token},
                sensitive=[token], expected={'honeycombio_dataset': [slug]},
                route=route, discovery=[base], reads=[detail])
