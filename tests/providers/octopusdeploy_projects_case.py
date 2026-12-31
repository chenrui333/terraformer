# SPDX-License-Identifier: Apache-2.0
"""Read the parts of a deployment process that a project needs, and the project with its trigger."""
import octopusdeploy_case

SPACE = 'Spaces-1'
API = f'/api/{SPACE}'


def case(key):
    base = octopusdeploy_case.case(key)
    server = f"https://{base['hosts'][0]}"

    def template(name, kind):
        return {'Id': f'template-{kind}', 'Name': name, 'Label': name, 'HelpText': 'Fixture', 'DefaultValue': 'one',
                'DisplaySettings': {'Octopus.ControlType': kind}}

    def retention(strategy, keep=0):
        return {'Strategy': strategy, 'Unit': 'Days' if keep else 'Items', 'QuantityToKeep': keep, 'ShouldKeepForever': not keep}

    def entry(identifier, name, **fields):
        return {'Id': identifier, 'SpaceId': SPACE, 'Name': name, 'Links': {}, **fields}

    variables = entry('LibraryVariableSets-1', 'Account IDs', Description='Shared', ContentType='Variables',
                      VariableSetId='variableset-1', Templates=[template('Region', 'SingleLineText')])
    objects = {
        'libraryvariablesets': [
            variables,
            # Both of these are left out: one is another resource, and one has a secret.
            entry('LibraryVariableSets-2', 'Functions', ContentType='ScriptModule', Templates=[]),
            entry('LibraryVariableSets-3', 'Tokens', ContentType='Variables', VariableSetId='variableset-3',
                  Templates=[{**template('Token', 'Sensitive'), 'DefaultValue': {'HasValue': True, 'NewValue': None}}]),
        ],
        'lifecycles': [entry(
            'Lifecycles-1', 'Stage to production', Description='Two phases', ReleaseRetentionPolicy=retention('Count', 3),
            TentacleRetentionPolicy=retention('Forever'), Phases=[
                {'Id': f'phase-{i}', 'Name': name, 'AutomaticDeploymentTargets': [], 'OptionalDeploymentTargets': [target],
                 'MinimumEnvironmentsBeforePromotion': 0, 'IsOptionalPhase': optional, 'IsPriorityPhase': False,
                 'ReleaseRetentionPolicy': None, 'TentacleRetentionPolicy': None}
                for i, (name, target, optional) in enumerate([('Stage', 'Environments-1', True), ('Production', 'Environments-2', False)], 1)])],
        'projectgroups': [entry('ProjectGroups-1', 'Utilities', Description='', Slug='utilities')],
        'projects': [entry(
            'Projects-1', 'Deploymark API', Description='Annotate deployments', Slug='deploymark-api', LifecycleId='Lifecycles-1',
            ProjectGroupId='ProjectGroups-1', IsDisabled=False, IsVersionControlled=False, AutoCreateRelease=False, DiscreteChannelRelease=False,
            DefaultGuidedFailureMode='EnvironmentDefault', DefaultToSkipIfAlreadyInstalled=True, TenantedDeploymentMode='Untenanted',
            DeploymentProcessId='deploymentprocess-Projects-1', VariableSetId='variableset-Projects-1',
            IncludedLibraryVariableSetIds=['LibraryVariableSets-1'], Templates=[], PersistenceSettings={'Type': 'Database'},
            ProjectConnectivityPolicy={'AllowDeploymentsToNoTargets': True, 'ExcludeUnhealthyTargets': False, 'SkipMachineBehavior': 'None', 'TargetRoles': []},
            Links={'DeploymentSettings': f'{API}/projects/Projects-1/deploymentsettings'})],
        'projecttriggers': [entry(
            'ProjectTriggers-1', 'Web targets', ProjectId='Projects-1', IsDisabled=False,
            Action={'ActionType': 'AutoDeploy', 'ShouldRedeployWhenMachineHasBeenDeployedTo': True},
            Filter={'FilterType': 'MachineFilter', 'EnvironmentIds': ['Environments-1'], 'Roles': ['web'],
                    'EventGroups': ['MachineAvailableForDeployment'], 'EventCategories': []})],
        'tagsets': [entry('TagSets-1', 'DevOps', Description='Tags', SortOrder=2, Type='MultiSelect', Scopes=['Tenant'], Tags=[])],
    }
    settings = {
        'Id': 'deploymentsettings-Projects-1', 'ProjectId': 'Projects-1', 'SpaceId': SPACE, 'DefaultGuidedFailureMode': 'EnvironmentDefault',
        'DefaultToSkipIfAlreadyInstalled': True, 'DeploymentChangesTemplate': '', 'ReleaseNotesTemplate': 'Notes',
        'ConnectivityPolicy': objects['projects'][0]['ProjectConnectivityPolicy'], 'Links': {}}
    # The client library asks for complete lists, except for these two.
    pages = {'lifecycles': '', 'projecttriggers': '/'}
    lists = {f'{API}/{name}' + pages.get(name, '/all'): name for name in objects}
    details = {f"{API}/{name}/{item['Id']}": item for name, items in objects.items() for item in items}
    details[f'{API}/projects/Projects-1/deploymentsettings'] = settings
    links = {'LibraryVariables': 'libraryvariablesets', 'Lifecycles': 'lifecycles', 'ProjectGroups': 'projectgroups', 'Projects': 'projects',
             'ProjectTriggers': 'projecttriggers', 'TagSets': 'tagsets'}

    def route(method, host, path, query, headers, body):
        if method == 'GET' and (path in lists or path in details) and headers.get('X-Octopus-ApiKey') == base['sensitive'][0] and server.endswith(host):
            if path in details:
                return 200, details[path]
            items = objects[lists[path]]
            return 200, items if path.endswith('/all') else {'Items': items, 'TotalResults': len(items), 'Links': {}}
        answer = base['route'](method, host, path, query, headers, body)
        if answer and path in ('/api', '/api/'):
            answer[1]['Links'] |= {link: f'{API}/{name}{{/id}}{{?skip,take,ids,partialName}}' for link, name in links.items()}
        return answer

    skipped = {'LibraryVariableSets-2', 'LibraryVariableSets-3'}
    types = {'libraryvariablesets': 'library_variable_set', 'lifecycles': 'lifecycle', 'projectgroups': 'project_group', 'projects': 'project',
             'projecttriggers': 'project_deployment_target_trigger', 'tagsets': 'tag_set'}

    def check_hcl(files):
        text = '\n'.join(files.values())
        for part in ('optional_deployment_targets', 'release_retention_with_strategy', 'connectivity_policy', 'MachineAvailableForDeployment', '"MultiSelect"'):
            if part not in text:
                raise RuntimeError(f'the configuration has no {part}')

    return {**base, 'args': [key, '--resources=' + ','.join(objects)],
            'expected': {'octopusdeploy_' + types[name]: [item['Id'] for item in items if item['Id'] not in skipped] for name, items in objects.items()},
            'outcome': {('unsupported', 'octopusdeploy_library_variable_set'): 1, ('credential', 'octopusdeploy_library_variable_set'): 1},
            'discovery': list(lists), 'reads': [path for path, item in details.items() if item['Id'] not in skipped],
            'check_hcl': check_hcl, 'route': route}
