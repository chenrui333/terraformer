# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-opsgenie-key'
    api = 'api.eu.opsgenie.com'
    team_id = '73629746-54d4-40de-8056-a525335bfec5'
    team = {'id': team_id, 'name': 'Platform', 'description': 'Platform on call'}
    base = '/v2/teams'
    detail = base + '/' + team_id

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != 'GenieKey ' + token:
            return 403, {'message': 'invalid key'}
        if path == base:
            return 200, {'data': [team]}
        if path == detail and query.get('identifierType') == ['id']:
            return 200, {'data': {**team, 'members': []}}
        return None

    return dict(args=[key, '--resources=team'], hosts=[api],
                env={'OPSGENIE_API_KEY': token, 'OPSGENIE_API_URL': api},
                sensitive=[token], expected={'opsgenie_team': [team_id]},
                route=route, discovery=[base], reads=[detail])
