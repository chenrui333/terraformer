# SPDX-License-Identifier: Apache-2.0
"""REST repository discovery and GraphQL branch protection import and refresh."""
import json

from github_case import ORG, REST, github_case


def case(key):
    base = REST + '/repos/demo/release-tools'
    repo_id = 'MDEwOlJlcG9zaXRvcnkzMjE='
    rule_id = 'MDIwOkJyYW5jaFByb3RlY3Rpb25SdWxlNjU0'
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
    discovery = {
        ORG + '/repos': [repo],
        base + '/hooks': [],
        base + '/branches': [dict(name='work', protected=False), dict(name='main', protected=True)],
        base + '/collaborators': [collaborator],
        base + '/keys': [deploy_key],
    }
    reads = {
        base: repo,
        base + '/invitations': [],
        base + '/keys/543': deploy_key,
    }
    expected = {
        'github_repository': ['release-tools'],
        'github_branch_protection': [rule_id],
        'github_repository_collaborator': ['release-tools:reviewer'],
        'github_repository_deploy_key': ['release-tools:543'],
    }

    def graphql(body):
        request = json.loads(body)
        query = request['query']
        variables = request['variables']
        if not query.startswith('query'):
            return None
        if 'repository(' in query and variables == {'name': 'release-tools', 'owner': 'demo'}:
            return 200, {'data': {'repository': {'id': repo_id}}}
        if 'node(' not in query:
            return None
        node = variables.get('id')
        # Neither the discovery ID nor the repository name is a GraphQL node ID.
        # The provider importer resolves the repository and matches the rule pattern.
        if node in ('release-tools:main', 'release-tools'):
            message = f"Could not resolve to a node with the global id of '{node}'"
            return 200, {'data': {'node': None}, 'errors': [{'type': 'NOT_FOUND', 'message': message}]}
        if node == repo_id and 'branchProtectionRules(' in query:
            rules = dict(nodes=[dict(id=rule_id, pattern='main')], pageInfo=dict(hasNextPage=False, endCursor=None))
            return 200, {'data': {'node': dict(id=repo_id, branchProtectionRules=rules)}}
        if node == rule_id and 'on BranchProtectionRule' in query:
            rule = dict(id=rule_id, pattern='main', repository=dict(id=repo_id, name='release-tools'),
                        requiresStatusChecks=True, requiresStrictStatusChecks=True,
                        requiredStatusCheckContexts=['build', 'test'], isAdminEnforced=True,
                        requiresApprovingReviews=True, requiredApprovingReviewCount=2,
                        requiresCodeOwnerReviews=True, dismissesStaleReviews=True,
                        allowsForcePushes=False, allowsDeletions=False, restrictsPushes=False,
                        pushAllowances=dict(nodes=[]), reviewDismissalAllowances=dict(nodes=[]),
                        bypassForcePushAllowances=dict(nodes=[]), bypassPullRequestAllowances=dict(nodes=[]))
            return 200, {'data': {'node': rule}}
        return None

    return github_case(key, 'repositories', discovery, reads, expected, graphql)
