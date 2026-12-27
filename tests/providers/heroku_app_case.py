# SPDX-License-Identifier: Apache-2.0
"""An app and an add-on whose config vars hold credentials."""
from heroku_case import case as pipeline_case


def case(key):
    base = pipeline_case(key)
    api, = base['hosts']
    token, basic = base['sensitive']
    app_id = '01234567-89ab-cdef-0123-456789abcdef'
    addon_id = '01234567-89ab-cdef-0123-456789abcde0'
    password = 'synthetic-database-password'
    app = dict(id=app_id, name='fixture-app', acm=False, git_url='https://git.heroku.com/fixture-app.git',
               web_url='https://fixture-app.example.test/', region={'id': app_id, 'name': 'us'}, generation={'id': app_id, 'name': 'cedar'},
               build_stack={'id': app_id, 'name': 'heroku-24'}, stack={'id': app_id, 'name': 'heroku-24'},
               owner={'id': app_id, 'email': 'owner@example.test'}, created_at='2025-01-01T00:00:00Z', updated_at='2025-01-01T00:00:00Z')
    addon = dict(id=addon_id, name='postgresql-fixture-1', app={'id': app_id, 'name': 'fixture-app'}, provider_id='fixture',
                 plan={'id': app_id, 'name': 'heroku-postgresql:essential-0'}, config_vars=['DATABASE_URL'], state='provisioned',
                 addon_service={'id': app_id, 'name': 'heroku-postgresql'})
    root = f'/apps/{app_id}'
    details = {root: app, f'/addons/{addon_id}': addon, f'{root}/buildpack-installations': [],
               f'{root}/config-vars': {'DATABASE_URL': f'postgres://app:{password}@db.example.test/app', 'API_PASSWORD': password}}
    lists = {f'{root}/addons': [addon], f'/addons/{addon_id}/addon-attachments': [],
             **{f'{root}/{name}': [] for name in ('features', 'webhooks', 'sni-endpoints', 'domains', 'log-drains', 'formation')}}

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != 'Basic ' + basic:
            return 401, {'id': 'unauthorized', 'message': 'unauthorized'}
        response = {**lists, **details}.get(path)
        return None if response is None else (200, response)

    def check_hcl(files):
        if any(name in text for text in files.values() for name in ('config_vars', 'DATABASE_URL')):
            raise RuntimeError('an import wrote config vars')

    return dict(base, args=[key, '--resources=app', '--filter=app=' + app_id], sensitive=[token, basic, password], route=route,
                expected={'heroku_app': [app_id], 'heroku_addon': [addon_id]}, discovery=[root, *lists], reads=list(details),
                check_hcl=check_hcl)
