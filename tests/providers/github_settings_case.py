# SPDX-License-Identifier: Apache-2.0
"""Rulesets, Actions variables, environments and labels beside a repository."""
from github_case import ORG, REST, github_case
from strict import strict


def case(key):
    repo = dict(id=321, name='release-tools', full_name='demo/release-tools', owner=dict(id=111, login='demo', type='Organization'))
    base = REST + '/repos/demo/release-tools'
    moment = '2026-03-04T05:06:07Z'
    commit_checks = {'type': 'required_status_checks', 'parameters': {
        'strict_required_status_checks_policy': True, 'do_not_enforce_on_create': False,
        'required_status_checks': [{'context': 'build', 'integration_id': 15368}]}}
    review = {'type': 'pull_request', 'parameters': {
        'dismiss_stale_reviews_on_push': True, 'require_code_owner_review': True, 'require_last_push_approval': False,
        'required_approving_review_count': 2, 'required_review_thread_resolution': True,
        'allowed_merge_methods': ['squash']}}
    # No excluded refs: the provider requires the argument even when it is empty.
    repo_ruleset = dict(id=9001, name='release branches', target='branch', source_type='Repository',
                        source='demo/release-tools', enforcement='active', node_id='RRS_repo',
                        bypass_actors=[dict(actor_id=222, actor_type='Team', bypass_mode='pull_request')],
                        conditions=dict(ref_name=dict(include=['refs/heads/release/*'], exclude=[])),
                        rules=[{'type': 'deletion'}, {'type': 'non_fast_forward'}, review, commit_checks])
    org_ruleset = dict(id=9101, name='all defaults', target='branch', source_type='Organization', source='demo',
                       enforcement='evaluate', node_id='RRS_org', bypass_actors=[],
                       conditions=dict(ref_name=dict(include=['~DEFAULT_BRANCH'], exclude=[]),
                                       repository_name=dict(include=['~ALL'], exclude=['sandbox-*'], protected=True)),
                       rules=[{'type': 'required_signatures'}, {'type': 'deletion'}])
    enterprise = dict(org_ruleset, id=9102, name='enterprise baseline', source_type='Enterprise', source='example')
    unsupported = dict(org_ruleset, id=9103, name='repository names', target='repository')
    inherited = dict(org_ruleset, name='inherited by the repository')
    literal = '${literal.region} %{ if true }'
    variables = [dict(name=name, value=value, created_at=moment, updated_at=moment)
                 for name, value in (('DEPLOY_REGION', literal), ('EMPTY', ''))]
    org_variable = dict(name='SHARED_REGISTRY', value='registry.example.test', visibility='selected',
                        created_at=moment, updated_at=moment)
    open_variable = dict(name='LOG_LEVEL', value='info', visibility='all', created_at=moment, updated_at=moment)
    environment = dict(id=71, name='production', can_admins_bypass=False,
                       deployment_branch_policy=dict(protected_branches=False, custom_branch_policies=True),
                       protection_rules=[
                           dict(id=1, type='wait_timer', wait_timer=30),
                           dict(id=2, type='required_reviewers', prevent_self_review=True,
                                reviewers=[dict(type='Team', reviewer=dict(id=222, slug='release'))]),
                           dict(id=3, type='branch_policy')])
    preview = dict(id=72, name='preview', can_admins_bypass=True, deployment_branch_policy=None, protection_rules=[])
    policies = [dict(id=81, name='release/*', type='branch'), dict(id=82, name='v*', type='tag')]
    labels = [dict(id=1, name='bug', color='d73a4a', description="Something isn't working", default=True),
              dict(id=2, name='type: docs', color='0e8a16', description='', default=False, url='https://github.example.test/l/2'),
              dict(id=3, name='urgent', color='b60205', description='Handle today', default=False),
              dict(id=4, name='type-003A--0020-docs', color='0e8a16', description='Same escaped name', default=False)]
    pages = {
        ORG + '/repos': (None, [repo]),
        ORG + '/rulesets': (None, [enterprise, unsupported, org_ruleset]),
        ORG + '/actions/variables': ('variables', [open_variable, org_variable]),
        base + '/rulesets': (None, [inherited, repo_ruleset]),
        base + '/actions/variables': ('variables', variables),
        base + '/environments': ('environments', [environment, preview]),
        base + '/environments/production/deployment-branch-policies': ('branch_policies', policies),
        base + '/labels': (None, labels),
    }
    details = {
        base: repo,
        ORG + '/rulesets/9101': org_ruleset,
        base + '/rulesets/9001': repo_ruleset,
        ORG + '/actions/variables/LOG_LEVEL': open_variable,
        ORG + '/actions/variables/SHARED_REGISTRY': org_variable,
        **{f"{base}/actions/variables/{v['name']}": v for v in variables},
        base + '/environments/production': environment,
        base + '/environments/preview': preview,
        base + '/environments/production/deployment-branch-policies/81': policies[0],
        base + '/environments/production/deployment-branch-policies/82': policies[1],
        base + '/labels/type: docs': labels[1],
        base + '/labels/urgent': labels[2],
        base + '/labels/type-003A--0020-docs': labels[3],
    }
    expected = {
        'github_repository_ruleset': ['9001'],
        'github_organization_ruleset': ['9101'],
        'github_actions_variable': ['release-tools:DEPLOY_REGION', 'release-tools:EMPTY'],
        'github_actions_organization_variable': ['LOG_LEVEL', 'SHARED_REGISTRY'],
        'github_repository_environment': ['release-tools:preview', 'release-tools:production'],
        'github_repository_environment_deployment_policy': ['release-tools:production:81', 'release-tools:production:82'],
        'github_issue_label': ['release-tools:type-003A--0020-docs', 'release-tools:type: docs', 'release-tools:urgent'],
    }
    config = github_case(
        key, 'repository_rulesets,organization_rulesets,actions_variables,repository_environments,issue_labels',
        {}, {}, expected)
    common = config['route']
    selected = ORG + '/actions/variables/SHARED_REGISTRY/repositories'

    def route(method, host, path, query, headers, body, *, other=False):
        response = common(method, host, path, query, headers, body, other=other)
        if response is not None or method != 'GET' or host != config['hosts'][0]:
            return response
        if headers.get('Authorization') != 'Bearer ' + config['env']['GITHUB_TOKEN']:
            return None
        if path in pages:
            field, items = pages[path]
            if path == ORG + '/repos' and other:
                items = [dict(repo, owner=dict(repo['owner'], id=777))]
            expected_query = {'per_page': ['100']}
            if path == base + '/rulesets':
                expected_query['includes_parents'] = ['false']
            page = query.pop('page', ['1'])
            if query != expected_query or page not in (['1'], ['2']):
                return None
            # A short first page still has a successor.
            window = items[:-1] if page == ['1'] and len(items) > 1 else items[-1:]
            link = {}
            if page == ['1'] and len(items) > 1:
                link = {'Link': f"<https://{host}{path}?per_page=100&page=2>; rel=\"next\""}
            return 200, {'total_count': len(items), field: window} if field else window, link
        if path == selected and set(query) == {'per_page'}:
            return 200, {'total_count': 1, 'repositories': [repo]}
        if path in details and query in ({}, {'includes_parents': ['false']}):
            return 200, details[path]
        return None

    def identity(kind, attrs):
        checks = {
            'github_repository_ruleset': lambda: (
                attrs['repository'], attrs['conditions'][0]['ref_name'][0]['include'], attrs['rules'][0]['deletion'],
                attrs['rules'][0]['pull_request'][0]['required_approving_review_count'],
                attrs['bypass_actors'][0]['actor_id'],
            ) == ('release-tools', ['refs/heads/release/*'], True, 2, 222),
            'github_organization_ruleset': lambda: (
                attrs['enforcement'], attrs['conditions'][0]['repository_name'][0]['exclude'],
                attrs['rules'][0]['required_signatures']) == ('evaluate', ['sandbox-*'], True),
            'github_actions_variable': lambda: (
                attrs['repository_id'], attrs['value']) == (321, literal if attrs['variable_name'] == 'DEPLOY_REGION' else ''),
            'github_actions_organization_variable': lambda: (attrs['selected_repository_ids'] or []) == (
                [321] if attrs['visibility'] == 'selected' else []),
            'github_repository_environment': lambda: attrs['environment'] == 'preview' or (
                attrs['wait_timer'], attrs['reviewers'][0]['teams'], attrs['prevent_self_review'],
                attrs['can_admins_bypass']) == (30, [222], True, False),
            'github_repository_environment_deployment_policy': lambda: (
                attrs['branch_pattern'] or None, attrs['tag_pattern'] or None) == (
                    ('release/*', None) if attrs['policy_id'] == 81 else (None, 'v*')),
            'github_issue_label': lambda: attrs['color'] == ('b60205' if attrs['name'] == 'urgent' else '0e8a16'),
        }
        if not checks[kind]():
            raise RuntimeError(f'incorrect {kind} after refresh: {attrs}')
        return attrs['id']

    # Reads used only by importers cannot appear in a plan.
    config.update(route=route, identity=identity, discovery=list(pages),
                  reads=[ORG, *(path for path in details if path != base), selected],
                  other_account=lambda: lambda *args: route(*args, other=True))
    return strict(config, individually=list(pages))
