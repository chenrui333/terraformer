# SPDX-License-Identifier: Apache-2.0
"""GitHub Enterprise Server: organization, team, and authenticated user reads."""
import json

HOST = 'github.example.test'
REST = '/api/v3'
ORG = REST + '/orgs/demo'


def github_case(key, resources, discovery, reads, expected, graphql=None, *, filters=(), direct=(), inherited=None,
                graphql_refresh=True):
    token = 'fixture-github-token-only'
    endpoint = f'https://{HOST}'

    user_keys = 'user_ssh_keys' in resources.split(',')

    def route(method, host, path, query, headers, body, *, other=False):
        if host != HOST or headers.get('Authorization') != 'Bearer ' + token:
            return None
        if graphql and (method, path) == ('POST', '/api/graphql') and not query:
            return graphql(body)
        if method != 'GET':
            return None
        if path == ORG and not query:
            return 200, dict(id=777 if other and not user_keys else 111, login='demo', type='Organization')
        if user_keys and path == REST + '/user' and not query:
            return 200, dict(id=888 if other else 333, login='alice', type='User')
        inherited_items = []
        if path.endswith('/collaborators'):
            # Provider refresh lists every collaborator, but only direct
            # grants may become resources.
            if query.get('affiliation') == ['direct']:
                query = {name: value for name, value in query.items() if name != 'affiliation'}
            else:
                inherited_items = (inherited or {}).get(path, [])
        if path in discovery and query in ({'per_page': ['100']}, {'per_page': ['100'], 'page': ['2']}):
            items = discovery[path] + inherited_items
            # A short first page is not the end of the collection when Link is present.
            page = query.get('page', ['1'])
            if page == ['1']:
                if len(items) > 1:
                    link = f'<{endpoint}{path}?page=2&per_page=100>; rel="next"'
                    return 200, items[:1], {'Link': link}
                return 200, items
            if page == ['2'] and len(items) > 1:
                return 200, items[1:]
        if path in reads and query == ({'per_page': ['100']} if path.endswith('/invitations') else {}):
            return 200, reads[path]
        return None

    required = [ORG, *reads]
    if graphql and graphql_refresh:
        required.append('/api/graphql')
    elif graphql:
        direct = [*direct, '/api/graphql']
    return dict(args=[key, '--owner=demo', '--resources=' + resources, *filters],
                hosts=[HOST], env={'GITHUB_BASE_URL': endpoint, 'GITHUB_TOKEN': token},
                sensitive=[token], discovery=[*discovery, *direct], reads=required, expected=expected, route=route,
                other_account=lambda: lambda *args: route(*args, other=True))


def case(key, *, filtered=False):
    team = dict(id=222, node_id='MDQ6VGVhbTIyMg==', name='Release Engineers', slug='release-engineers',
                description='Manage releases', privacy='closed', notification_setting='notifications_disabled',
                members_count=2)
    users = [dict(id=333, login='alice'), dict(id=444, login='bob')]
    repository = dict(id=555, name='handbook', full_name='demo/handbook', role_name='maintain')
    # RFC 8032 §7.1 test 1, public bytes only, in OpenSSH format.
    public_key = dict(id=666, title='Fixture workstation',
                      key='ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINdamAGCsQq31Uv+08lkBzoO4XLz2qYjJa8CGmj3B1Ea')
    by_slug = ORG + '/teams/release-engineers'
    by_id = REST + '/organizations/111/team/222'
    discovery = {
        ORG + '/members': users,
        ORG + '/teams': [team],
        by_slug + '/repos': [dict(id=556, name='other', full_name='external/other'), repository],
        REST + '/user/keys': [public_key],
    }
    reads = {
        ORG + '/memberships/alice': dict(role='admin', state='active', user=users[0]),
        ORG + '/memberships/bob': dict(role='member', state='active', user=users[1]),
        by_id: team,
        by_id + '/memberships/alice': dict(role='maintainer', state='active'),
        by_id + '/memberships/bob': dict(role='member', state='active'),
        by_id + '/repos/demo/handbook': repository,
        REST + '/user/keys/666': public_key,
    }
    expected = {
        'github_membership': ['demo:alice', 'demo:bob'],
        'github_team': ['222'],
        'github_team_membership': ['222:alice', '222:bob'],
        'github_team_repository': ['222:handbook'],
        'github_user_ssh_key': ['666'],
    }

    def graphql(body):
        request = json.loads(body)
        query, variables = request['query'], request['variables']
        if not query.startswith('query TerraformerTeamMembers(') or 'members(first:100, after:$cursor' not in query:
            return None
        for cursor, user, more in ((None, users[0], True), ('next', users[1], False)):
            if variables == {'owner': 'demo', 'slug': team['slug'], 'cursor': cursor}:
                nodes = [dict(login=user['login'])]
                if 'membership:IMMEDIATE' not in query:
                    nodes.append(dict(login='child-team-member'))
                members = dict(nodes=nodes, pageInfo=dict(hasNextPage=more, endCursor='next' if more else None))
                return 200, {'data': {'organization': {'team': dict(databaseId=team['id'], members=members)}}}
        return None

    if filtered:
        return github_case(key, 'teams,user_ssh_keys',
                           {path: discovery[path] for path in (by_slug + '/repos', REST + '/user/keys')},
                           {path: reads[path] for path in (by_id, by_id + '/repos/demo/handbook', REST + '/user/keys/666')},
                           {name: expected[name] for name in ('github_team', 'github_team_repository', 'github_user_ssh_key')},
                           filters=['--filter=team=222:999', '--filter=team=222',
                                    "--filter=team_repository='222:handbook'"], direct=[by_id])
    return github_case(key, 'members,teams,user_ssh_keys', discovery, reads, expected, graphql, graphql_refresh=False)
