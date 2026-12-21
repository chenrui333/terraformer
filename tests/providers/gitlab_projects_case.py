# SPDX-License-Identifier: Apache-2.0
"""Group-scoped inventory with inherited branch protection and a direct member."""
import gitlab_case


def case(key):
    config = gitlab_case.case(key)
    authenticate = config['route']
    inventory = '/api/v4/groups/demo/projects'
    base = '/api/v4/projects/987'
    project = dict(id=987, name='App', path='app', path_with_namespace='demo/app',
                   namespace=dict(id=123, path='demo', kind='group'), visibility='private',
                   default_branch='main', merge_method='merge', squash_option='default_off',
                   web_url='https://gitlab.example.test/demo/app', build_timeout=3600,
                   build_git_strategy='fetch', auto_cancel_pending_pipelines='enabled',
                   auto_devops_deploy_strategy='continuous', runners_token='fixture-project-runner-token',
                   ci_id_token_sub_claim_components=['project_path', 'ref_type', 'ref'],
                   issues_access_level='enabled', merge_requests_access_level='enabled',
                   repository_access_level='enabled', builds_access_level='enabled',
                   shared_runners_enabled=True, group_runners_enabled=True)
    member = dict(id=789, username='developer', name='Developer', access_level=30, state='active')

    def route(method, host, path, query, headers, body):
        common = authenticate(method, host, path, query, headers, body)
        if common is not None or method != 'GET':
            return common
        if path == inventory and query.get('with_shared') == ['false']:
            return 200, [project]
        if path == base:
            return 200, project
        if path == base + '/push_rule':
            return 404, {'message': '404 Not Found'}
        if path == base + '/protected_branches':
            return 200, [dict(name='main', inherited=True)]
        if path == base + '/protected_tags':
            return 200, []
        if path == base + '/members':
            return 200, [member]
        if path == base + '/members/789':
            return 200, member
        return None

    config['args'][1] = '--resources=projects'
    config['sensitive'].append(project['runners_token'])
    config.update(route=route, expected={'gitlab_project': ['987'], 'gitlab_project_membership': ['987:789']},
                  discovery=[inventory, base + '/members', base + '/protected_branches', base + '/protected_tags'],
                  reads=[base, base + '/push_rule', base + '/members/789'])
    return config
