# SPDX-License-Identifier: Apache-2.0
"""Repositories, their direct access, webhooks without secrets, and branch protection."""
import json

from github_case import HOST, ORG, REST, github_case


def case(key, *, filtered=False):
    base = REST + '/repos/demo/release-tools'
    repo_id = 'MDEwOlJlcG9zaXRvcnkzMjE='
    rule_id = 'MDIwOkJyYW5jaFByb3RlY3Rpb25SdWxlNjU0'
    wildcard_id = 'MDIwOkJyYW5jaFByb3RlY3Rpb25SdWxlNjU1'
    rules = {rule_id: 'main', wildcard_id: 'release/*'}
    repo = dict(id=321, node_id=repo_id, name='release-tools', full_name='demo/release-tools',
                description='Release automation', default_branch='main', topics=['automation', 'release'],
                private=True, visibility='private', fork=False, archived=False, has_issues=True,
                allow_merge_commit=True, allow_squash_merge=True, allow_rebase_merge=False,
                delete_branch_on_merge=True, merge_commit_title='MERGE_MESSAGE', merge_commit_message='PR_TITLE',
                squash_merge_commit_title='PR_TITLE', squash_merge_commit_message='PR_BODY')
    collaborator = dict(id=432, login='reviewer', role_name='triage')
    # RFC 8032 §7.1 test 2, public bytes only.
    deploy_key = dict(id=543, title='release-reader', read_only=True,
                      key='ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAID1AF8PoQ4lakrcKp00bfrycmCzPLsSWjMDNVfEq9GYM')
    handbook = dict(repo, id=322, node_id='MDEwOlJlcG9zaXRvcnkzMjI=', name='handbook', full_name='demo/handbook')
    handbook_path = REST + '/repos/demo/handbook'
    url_token = 'fixture-webhook-token-not-for-output'

    def hook(number, url='https://ci.example.test/github-webhook/', active=True, **config):
        return dict(id=number, type='Repository', name='web', active=active, events=['push', 'release'],
                    url=f'https://{HOST}{base}/hooks/{number}',
                    config=dict(url=url, content_type='json', insecure_ssl='0', **config))

    # An omitted "active" would enable the hook, because it defaults to true.
    paused, org_hook = hook(901, active=False), hook(904)
    # GitHub masks secrets. The provider cannot update such a hook safely.
    unsafe = [hook(902, secret='********'), hook(903, url='https://ci.example.test/hook?token=' + url_token)]
    discovery = {
        ORG + '/repos': [handbook, repo],
        handbook_path + '/hooks': [],
        handbook_path + '/collaborators': [],
        handbook_path + '/keys': [],
        base + '/hooks': [paused, *unsafe],
        ORG + '/hooks': [org_hook, *unsafe],
        base + '/collaborators': [collaborator],
        base + '/keys': [deploy_key],
    }
    reads = {
        base: repo,
        handbook_path: handbook,
        base + '/invitations': [],
        base + '/keys/543': deploy_key,
        base + '/hooks/901': paused,
        ORG + '/hooks/904': org_hook,
    }
    expected = {
        'github_repository': ['handbook', 'release-tools'],
        'github_branch_protection': sorted(rules),
        'github_repository_collaborator': ['release-tools:reviewer'],
        'github_repository_deploy_key': ['release-tools:543'],
        'github_repository_webhook': ['901'],
        'github_organization_webhook': ['904'],
    }

    def graphql(body):
        request = json.loads(body)
        query = request['query']
        variables = request['variables']
        if not query.startswith('query'):
            return None
        if query.startswith('query TerraformerRules(') and 'branchProtectionRules(first:100, after:$cursor)' in query:
            for parent, cursor, ids, more in (
                (handbook, None, [], False), (repo, None, [rule_id], True), (repo, 'next', [wildcard_id], False)
            ):
                if variables == {'owner': 'demo', 'name': parent['name'], 'cursor': cursor}:
                    page = dict(nodes=[dict(id=i, pattern=rules[i]) for i in ids],
                                pageInfo=dict(hasNextPage=more, endCursor='next' if more else None))
                    return 200, {'data': {'repository': dict(id=parent['node_id'], nameWithOwner=parent['full_name'],
                                                             viewerCanAdminister=True, branchProtectionRules=page)}}
        if 'node(' not in query or set(variables) != {'id'}:
            return None
        node = variables['id']
        if node in rules and 'on BranchProtectionRule' in query:
            rule = dict(id=node, pattern=rules[node], repository=dict(id=repo_id, name='release-tools'),
                        requiresStatusChecks=True, requiresStrictStatusChecks=True,
                        requiredStatusCheckContexts=['build', 'test'], isAdminEnforced=True,
                        requiresApprovingReviews=True, requiredApprovingReviewCount=2,
                        requiresCodeOwnerReviews=True, dismissesStaleReviews=True,
                        allowsForcePushes=False, allowsDeletions=False, restrictsPushes=False,
                        pushAllowances=dict(nodes=[]), reviewDismissalAllowances=dict(nodes=[]),
                        bypassForcePushAllowances=dict(nodes=[]), bypassPullRequestAllowances=dict(nodes=[]))
            return 200, {'data': {'node': rule}}
        return None

    if filtered:
        # No organization list, other repository, hook, key, or collaborator
        # routes. The second-page wildcard is the only matching child.
        return github_case(key, 'repositories', {}, {base: repo},
                           {'github_repository': ['release-tools'], 'github_branch_protection': [wildcard_id]},
                           graphql, filters=['--filter=repository=handbook:release-tools',
                                             '--filter=repository=release-tools',
                                             "--filter=branch_protection='release-tools:release/*'"], direct=[base])
    # An organization owner has access without a grant on the repository.
    result = github_case(key, 'repositories,organization_webhooks', discovery, reads, expected, graphql,
                         inherited={base + '/collaborators': [dict(id=433, login='org-owner', role_name='admin')]})
    result['sensitive'].extend([url_token, '********'])
    return result
