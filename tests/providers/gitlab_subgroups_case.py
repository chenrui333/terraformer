# SPDX-License-Identifier: Apache-2.0
"""A group with two levels of subgroups on two pages, and a project in one of them."""
import gitlab_projects_case


def case(key):
    config = gitlab_projects_case.case(key)
    common = config['route']
    api = '/api/v4'
    listed, inventory = f'{api}/groups/demo/descendant_groups', f'{api}/groups/demo/projects'

    def example(path, **query):
        return common('GET', '', path, query, {'PRIVATE-TOKEN': config['env']['GITLAB_TOKEN']}, b'')[1]

    root, project = example(f'{api}/groups/demo'), example(inventory, with_shared=['false'])[0]
    member = example(f'{api}/groups/123/members')
    # Paths that differ only in punctuation must not share an address.
    groups = [{**root, 'id': number, 'path': path.rsplit('/', 1)[-1], 'name': path.rsplit('/', 1)[-1], 'full_path': path,
               'parent_id': parent, 'web_url': f'https://gitlab.example.test/groups/{path}'}
              for number, path, parent in ((124, 'demo/tools', 123), (125, 'demo/tools/cli', 124), (126, 'demo/tools__cli', 123))]
    nested = {**project, 'id': 988, 'path': 'cli', 'name': 'CLI', 'path_with_namespace': 'demo/tools/cli/cli',
              'namespace': {'id': 125, 'path': 'cli', 'kind': 'group'}, 'web_url': 'https://gitlab.example.test/demo/tools/cli/cli'}
    details = {f'{api}/projects/988': nested}
    for group in groups:
        base = f"{api}/groups/{group['id']}"
        details.update({base: group, f'{base}/members': member, f'{base}/members/456': member[0]})

    def route(method, host, path, query, headers, body):
        # Children of the nested project look like those of the other one.
        reply = common(method, host, path.replace(f'{api}/projects/988/', f'{api}/projects/987/'), query, headers, body)
        if method != 'GET' or reply and reply[0] == 401:
            return reply
        if path == listed and query.get('all_available') == ['true']:
            return (200, groups[2:]) if query.get('page') == ['2'] else (200, groups[:2], {'X-Next-Page': '2'})
        if path == inventory:
            return (200, [project, nested]) if query.get('include_subgroups') == ['true'] else None
        return (200, details[path]) if path in details else reply

    config['args'][1] = '--resources=groups,projects'
    config['args'].append('--include-subgroups')
    numbers = [123, *(group['id'] for group in groups)]
    config.update(
        route=route,
        discovery=[f'{api}/groups/demo', listed, inventory, *(f'{api}/groups/{number}/members' for number in numbers),
                   *(f'{api}/projects/{number}/{kind}' for number in (987, 988) for kind in ('members', 'protected_branches', 'protected_tags'))],
        reads=[*(f'{api}/groups/{number}{path}' for number in numbers for path in ('', '/members/456')),
               *(f'{api}/projects/{number}{path}' for number in (987, 988) for path in ('', '/push_rule', '/members/789'))],
        expected={'gitlab_group': [str(number) for number in numbers], 'gitlab_group_membership': [f'{number}:456' for number in numbers],
                  'gitlab_project': ['987', '988'], 'gitlab_project_membership': ['987:789', '988:789']})
    return config
