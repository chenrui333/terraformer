# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-launchdarkly-token-only'
    api = 'app.launchdarkly.com'
    team = dict(key='fixture-team', name='Example Team', description='Qualification', _version=1)
    base = '/api/v2/teams/fixture-team'
    summary = dict(_id='65aa00000000000000000001', role='reader', email='member@example.test', _links={})
    member = dict(summary, _pendingInvite=False, _verified=True, customRoles=[], mfa='enabled',
                  _lastSeen=1735776000000, creationDate=1735689600000)
    roles = dict(items=[{'key': 'fixture-role', 'name': 'Example Role'}], totalCount=1)
    maintainers = dict(items=[summary], totalCount=1)

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != token:
            return 401, {'code': 'unauthorized', 'message': 'unauthorized'}
        if path == '/api/v2/teams':
            return 200, dict(items=[team], totalCount=1)
        if path == base:
            return 200, dict(team, roles=roles, maintainers=maintainers, roleAttributes={},
                             projects={'items': [], 'totalCount': 0})
        # The provider reads the three sets separately, not from the expanded team alone.
        if path == '/api/v2/members' and query.get('filter') == ['team:fixture-team']:
            return 200, dict(items=[member], totalCount=1, _links={})
        if path == base + '/roles':
            return 200, roles
        if path == base + '/maintainers':
            return 200, maintainers
        return None

    return dict(args=[key, '--resources=team', '--filter=team=fixture-team'], hosts=[api],
                env={'LAUNCHDARKLY_ACCESS_TOKEN': token}, sensitive=[token], expected={'launchdarkly_team': ['fixture-team']},
                route=route, discovery=['/api/v2/teams'],
                reads=[base, '/api/v2/members', base + '/roles', base + '/maintainers'])
