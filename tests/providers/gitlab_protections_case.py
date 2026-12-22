# SPDX-License-Identifier: Apache-2.0
"""Enterprise branch and tag protections with role, user, group and key access."""
import gitlab_projects_case
from strict import strict


def case(key):
    config = gitlab_projects_case.case(key)
    common = config['route']
    base = '/api/v4/projects/987'
    branches, tags = base + '/protected_branches', base + '/protected_tags'

    def level(value, name, **owner):
        return {'id': 1, 'access_level': value, 'access_level_description': name, 'user_id': None, 'group_id': None, **owner}

    inherited = dict(id=1, name='main', inherited=True)
    branch = dict(id=2, name='release/*', inherited=False, allow_force_push=False, code_owner_approval_required=True,
                  push_access_levels=[level(0, 'No one'), level(40, 'Deploy key', deploy_key_id=55)],
                  merge_access_levels=[level(40, 'Maintainers'), level(40, 'Developer', user_id=789)],
                  unprotect_access_levels=[level(40, 'Maintainers')])
    escaped = dict(branch, id=3, name='release-002F-*', allow_force_push=True, code_owner_approval_required=False,
                   push_access_levels=[level(30, 'Developers + Maintainers')],
                   merge_access_levels=[level(30, 'Developers + Maintainers')])
    tag = dict(name='v*', create_access_levels=[level(40, 'Maintainers'), level(40, 'Developer', user_id=789),
                                                level(40, 'Platform', group_id=123)])
    plain = dict(name='nightly', create_access_levels=[level(30, 'Developers + Maintainers')])
    details = {f"{branches}/{item['name']}": item for item in (branch, escaped)}
    details.update({f"{tags}/{item['name']}": item for item in (tag, plain)})
    pages = {branches: [[inherited, branch], [escaped]], tags: [[tag], [plain]]}

    def route(method, host, path, query, headers, body):
        token = config['env']['GITLAB_TOKEN']
        # The importer and the provider authenticate differently.
        if method == 'GET' and token in (headers.get('PRIVATE-TOKEN'), headers.get('Authorization', '').removeprefix('Bearer ')):
            if path in ('/api/v4/version', '/api/v4/metadata'):
                return 200, {'version': '19.6.0', 'revision': 'abcde', 'enterprise': True}
            if path in pages:
                if query.get('page') == ['2']:
                    return 200, pages[path][1]
                if 'page' not in query:
                    return 200, pages[path][0], {'X-Next-Page': '2'}
                return None
            if path in details and not query:
                return 200, details[path]
        return common(method, host, path, query, headers, body)

    def identity(kind, attrs):
        if kind == 'gitlab_branch_protection' and attrs['branch'] == branch['name']:
            access = (sorted((e['access_level'] or '', e['deploy_key_id'] or 0) for e in attrs['allowed_to_push']),
                      sorted((e['access_level'] or '', e['user_id'] or 0) for e in attrs['allowed_to_merge']),
                      attrs['code_owner_approval_required'])
            if access != ([('', 55), ('no one', 0)], [('', 789), ('maintainer', 0)], True):
                raise RuntimeError(f'incorrect branch protection access: {access}')
        if kind == 'gitlab_tag_protection' and attrs['tag'] == tag['name']:
            owners = sorted((e['user_id'] or 0, e['group_id'] or 0) for e in attrs['allowed_to_create'])
            if attrs['create_access_level'] != 'maintainer' or owners != [(0, 123), (789, 0)]:
                raise RuntimeError(f'incorrect tag protection access: {owners}')
        return attrs['id']

    ids = [f"987:{item['name']}" for item in (branch, escaped, tag, plain)]
    config['args'].append('--filter=Name=id;Value=' + ':'.join(f"'{i}'" for i in ids))
    config.update(route=route, identity=identity, reads=list(details),
                  expected={'gitlab_branch_protection': sorted(ids[:2]), 'gitlab_tag_protection': sorted(ids[2:])})
    return strict(config, individually=config['discovery'])
