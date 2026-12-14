# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-mackerel-key'
    api = 'api.mackerelio.com'
    setting_id = '4GqAL3rT123'
    setting = {'id': setting_id, 'name': 'Platform incidents', 'memo': 'Group platform alerts',
               'serviceScopes': ['platform'], 'roleScopes': [], 'monitorScopes': [],
               'notificationInterval': 30}
    base = '/api/v0/alert-group-settings'
    detail = base + '/' + setting_id

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('X-Api-Key') != token:
            return 403, {'error': {'message': 'invalid key'}}
        if path == base:
            return 200, {'alertGroupSettings': [setting]}
        if path == detail:
            return 200, setting
        return None

    return dict(args=[key, '--resources=alert_group_setting'], hosts=[api],
                env={'MACKEREL_API_KEY': token}, sensitive=[token],
                expected={'mackerel_alert_group_setting': [setting_id]},
                route=route, discovery=[base], reads=[detail])
