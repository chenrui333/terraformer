# SPDX-License-Identifier: Apache-2.0
"""GHES Actions settings with organization ownership and selected repository access."""
from github_case import ORG, REST, github_case


def case(key):
    repo = {'id': 321, 'name': 'release', 'full_name': 'demo/release'}
    repository = REST + '/repos/demo/release'
    permissions = ORG + '/actions/permissions'
    workflow = permissions + '/workflow'
    groups = ORG + '/actions/runner-groups'
    group = {'id': 42, 'name': 'Production', 'visibility': 'selected', 'default': False, 'inherited': False,
             'allows_public_repositories': False, 'restricted_to_workflows': True,
             'selected_workflows': ['demo/release/.github/workflows/publish.yml@refs/heads/main']}
    environments = repository + '/environments'
    variables = environments + '/blue:green/variables'
    variable = {'name': 'REGION', 'value': '${literal.region}',
                'created_at': '2025-01-01T00:00:00Z', 'updated_at': '2025-02-01T00:00:00Z'}
    details = {
        permissions: {'enabled_repositories': 'selected', 'allowed_actions': 'selected', 'sha_pinning_required': True},
        permissions + '/selected-actions': {'github_owned_allowed': False, 'verified_allowed': True,
                                            'patterns_allowed': ['demo/*']},
        workflow: {'default_workflow_permissions': 'read', 'can_approve_pull_request_reviews': False},
        groups + '/42': group,
        variables + '/REGION': variable,
    }
    expected = {'github_actions_organization_permissions': ['demo'],
                'github_actions_organization_workflow_permissions': ['demo'],
                'github_actions_runner_group': ['42'],
                'github_actions_environment_variable': ['release:blue??green:REGION']}
    fixture = github_case(key, 'actions_permissions,actions_runner_groups,environment_variables', {}, details, expected,
                          filters=['--filter=actions_organization_permissions=demo',
                                   '--filter=actions_organization_workflow_permissions=demo',
                                   "--filter=actions_environment_variable='release:blue??green:REGION'"],
                          direct=[permissions, workflow, groups, repository, environments, variables])
    common = fixture['route']
    selections = [permissions + '/repositories', groups + '/42/repositories']
    fixture['reads'].extend(selections)
    fixture['deny_individually'] = [groups + '/42']

    def route(method, host, path, query, headers, body, *, other=False):
        response = common(method, host, path, query, headers, body, other=other)
        if response is not None or method != 'GET' or host != fixture['hosts'][0]:
            return response
        if headers.get('Authorization') != 'Bearer ' + fixture['env']['GITHUB_TOKEN']:
            return None
        # Discovery and the variable importer resolve the repository. CLI
        # refresh uses the repository name and ID already stored in state.
        if path == repository and not query:
            return 200, repo
        if query == {'per_page': ['100']}:
            if path in selections:
                return 200, {'total_count': 1, 'repositories': [repo]}
            if path == environments:
                return 200, {'total_count': 2, 'environments': [{'name': 'preview'}, {'name': 'blue:green'}]}
            if path == variables:
                return 200, {'total_count': 2, 'variables': [dict(variable, name='OTHER'), variable]}
            if path == groups:
                link = f'<https://{host}{path}?page=2&per_page=100>; rel="next"'
                return 200, {'total_count': 3, 'runner_groups': [dict(group, id=1, default=True),
                                                                dict(group, id=2, inherited=True)]}, {'Link': link}
        if path == groups and query == {'page': ['2'], 'per_page': ['100']}:
            return 200, {'total_count': 3, 'runner_groups': [group]}
        return None

    def identity(kind, attrs):
        checks = {
            'github_actions_organization_permissions': lambda: (
                attrs['allowed_actions_config'][0]['github_owned_allowed'] is False and
                attrs['enabled_repositories_config'][0]['repository_ids'] == [321] and attrs['sha_pinning_required']),
            'github_actions_organization_workflow_permissions': lambda: (
                attrs['organization_slug'] == 'demo' and attrs['default_workflow_permissions'] == 'read' and
                attrs['can_approve_pull_request_reviews'] is False),
            'github_actions_runner_group': lambda: (
                attrs['selected_repository_ids'] == [321] and attrs['selected_workflows'] == group['selected_workflows']),
            'github_actions_environment_variable': lambda: (
                attrs['repository_id'] == 321 and attrs['environment'] == 'blue:green' and attrs['value'] == variable['value']),
        }
        if not checks[kind]():
            raise RuntimeError(f'incomplete {kind} after refresh')
        return attrs['id']

    fixture.update(route=route, other_account=lambda: lambda *args: route(*args, other=True), identity=identity)
    return fixture
