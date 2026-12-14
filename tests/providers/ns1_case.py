# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'local-ns1'
    api = 'api.nsone.net'
    team_id = '5d65d8cc1ee7440001a76c21'
    team = {'id': team_id, 'name': 'Platform DNS', 'ip_whitelist': [],
            'permissions': {'dns': {'view_zones': True, 'zones_allow': ['example.invalid'],
                                    'zones_allow_by_default': False},
                            'security': {'manage_global_2fa': False, 'manage_active_directory': False}}}
    base = '/v1/account/teams'
    detail = base + '/' + team_id

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('X-NSONE-Key') != token:
            return 403, {'message': 'invalid key'}
        if path == base:
            return 200, [team]
        if path == detail:
            return 200, team
        return None

    return dict(args=[key, '--resources=team'], hosts=[api], env={'NS1_APIKEY': token},
                sensitive=[token], expected={'ns1_team': [team_id]},
                route=route, discovery=[base], reads=[detail])
