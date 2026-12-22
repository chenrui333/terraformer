# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-grafana-token-only'
    api = 'grafana.example.test'
    folder = {'id': 7, 'uid': 'platform', 'title': 'Platform', 'url': '/dashboards/f/platform/platform',
              'parentUid': '', 'version': 1, 'hasAcl': False, 'canSave': True, 'canEdit': True,
              'canAdmin': True, 'canDelete': True}
    dashboard = {'id': 42, 'uid': 'requests', 'title': 'Requests', 'version': 3, 'schemaVersion': 39,
                 'tags': ['fixture'], 'timezone': 'utc', 'panels': []}
    meta = {'type': 'db', 'slug': 'requests', 'url': '/d/requests/requests', 'folderId': 7,
            'folderUid': 'platform', 'folderTitle': 'Platform', 'provisioned': False, 'version': 3}
    search = '/api/search'
    folder_path = '/api/folders/platform'
    dashboard_path = '/api/dashboards/uid/requests'

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != 'Bearer ' + token:
            return 401, {'message': 'invalid API key'}
        if headers.get('X-Grafana-Org-Id') != '1':
            return None
        if path == search:
            if query.get('page') != ['1']:
                return 200, []
            kind = query.get('type', [''])[0]
            if kind == 'dash-folder':
                return 200, [{'id': 7, 'uid': 'platform', 'title': 'Platform', 'type': kind}]
            if kind == 'dash-db':
                return 200, [{'id': 42, 'uid': 'requests', 'title': 'Requests', 'type': kind,
                              'folderUid': 'platform'}]
            return 200, []
        if path == folder_path:
            return 200, folder
        if path == dashboard_path:
            return 200, {'dashboard': dashboard, 'meta': meta}
        return None

    def request_name(host, path, query):
        # Folders and dashboards share one search endpoint.
        return f"{path}?type={query.get('type', [''])[0]}" if path == search else path

    return dict(args=[key, '--resources=grafana_folder,grafana_dashboard'], hosts=[api],
                env={'GRAFANA_AUTH': token, 'GRAFANA_URL': 'https://' + api},
                sensitive=[token], route=route,
                expected={'grafana_dashboard': ['1:requests'], 'grafana_folder': ['1:platform']},
                request_name=request_name, discovery=[f'{search}?type={kind}' for kind in ('dash-folder', 'dash-db')],
                reads=[folder_path, dashboard_path])
