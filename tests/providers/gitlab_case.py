# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-gitlab-token-only'
    runner = 'fixture-never-emit-runner-token'
    endpoint = 'https://gitlab.example.test/api/v4/'
    group = dict(id=123, name='Demo', path='demo', full_path='demo', full_name='Demo',
                 description='Qualification', visibility='private', runners_token=runner,
                 project_creation_level='developer', subgroup_creation_level='maintainer',
                 default_branch_protection=2, shared_runners_setting='enabled',
                 request_access_enabled=True, mentions_disabled=False, lfs_enabled=True,
                 web_url='https://gitlab.example.test/groups/demo')
    member = dict(id=456, username='sample', name='Sample', access_level=30, state='active')
    base = '/api/v4/groups/123'

    def route(method, host, path, query, headers, body):
        if method != 'GET':
            return None
        if headers.get('PRIVATE-TOKEN') != token and headers.get('Authorization') != 'Bearer ' + token:
            return 401, {'message': 'unauthorized'}
        if path in ('/api/v4/version', '/api/v4/metadata'):
            return 200, {'version': '19.6.0', 'revision': 'abcde', 'enterprise': False}
        if path == '/api/v4/user':
            return 200, member
        if path in ('/api/v4/groups/demo', base):
            return 200, group
        if path == '/api/v4/groups/demo/descendant_groups':
            return 200, []
        if path == base + '/members':
            return 200, [member]
        if path == base + '/members/456':
            return 200, member
        return None

    return dict(args=[key, '--resources=groups', '--group=demo', '--base-url=' + endpoint],
                hosts=['gitlab.example.test'], env={'GITLAB_BASE_URL': endpoint, 'GITLAB_TOKEN': token},
                sensitive=[token, runner], expected={'gitlab_group': ['123'], 'gitlab_group_membership': ['123:456']},
                route=route, discovery=['/api/v4/groups/demo', base + '/members'],
                reads=[base, base + '/members/456'])
