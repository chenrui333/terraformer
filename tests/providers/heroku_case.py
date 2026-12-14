# SPDX-License-Identifier: Apache-2.0
from base64 import b64encode


def case(key):
    token = 'fixture-heroku-token-only'
    basic = b64encode((':' + token).encode()).decode()
    api = 'api.heroku.com'
    pipeline_id = 'e0e155cf-1cae-448d-87bc-2f4386fcf76a'
    pipeline = dict(id=pipeline_id, name='fixture-pipeline',
                    owner={'id': '2acf7d0a-740b-40fd-8a30-41ff54626027', 'type': 'team'},
                    created_at='2025-01-01T00:00:00Z', updated_at='2025-01-02T00:00:00Z')
    detail = '/pipelines/' + pipeline_id

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != 'Basic ' + basic:
            return 401, {'id': 'unauthorized', 'message': 'unauthorized'}
        if path == '/pipelines':
            return 200, [pipeline]
        if path == detail:
            return 200, pipeline
        return None

    return dict(args=[key, '--resources=pipeline', '--filter=pipeline=' + pipeline_id], hosts=[api],
                env={'HEROKU_API_KEY': token}, sensitive=[token, basic], expected={'heroku_pipeline': [pipeline_id]},
                route=route, discovery=['/pipelines'], reads=[detail])
