# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-pagerduty-token'
    api = 'api.pagerduty.com'
    teams = [{'id': team_id, 'type': 'team', 'name': name, 'description': name + ' on call',
              'default_role': 'responder', 'html_url': 'https://fixture.example.invalid/teams/' + team_id}
             for team_id, name in [('PQUAL01', 'Platform'), ('PQUAL02', 'Operations')]]
    details = {'/teams/' + team['id']: team for team in teams}
    members = [path + '/members' for path in details]

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != 'Token token=' + token:
            return 403, {'error': {'message': 'invalid token'}}
        if path == '/abilities':
            return 200, {'abilities': ['teams']}
        if path == '/teams':
            # Both the team and membership scans must follow the next offset.
            offset = query.get('offset', ['0'])
            if offset not in (['0'], ['1']):
                return None
            index = int(offset[0])
            return 200, {'teams': [teams[index]], 'limit': 1, 'offset': index, 'more': index == 0}
        if path in members:
            return 200, {'members': [], 'limit': 25, 'offset': 0, 'more': False}
        if path in details:
            return 200, {'team': details[path]}
        return None

    return dict(args=[key, '--resources=team'], hosts=[api], env={'PAGERDUTY_TOKEN': token},
                sensitive=[token], expected={'pagerduty_team': ['PQUAL01', 'PQUAL02']},
                route=route, discovery=['/teams', *members], reads=list(details))
