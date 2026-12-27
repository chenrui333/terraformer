# SPDX-License-Identifier: Apache-2.0
"""A toolchain outside the default region, with a Tekton pipeline that uses secrets."""
import json

from ibm_case import case as vpc_case


def case(key):
    base = vpc_case(key)
    region, group = 'us-east', 'b' * 32
    catalog, controller = 'globalcatalog.cloud.ibm.com', 'resource-controller.cloud.ibm.com'
    search, devops = 'api.global-search-tagging.cloud.ibm.com', f'api.{region}.devops.cloud.ibm.com'
    token = next(secret for secret in base['sensitive'] if secret.count('.') == 2)

    def guid(prefix):
        return f'{prefix}-0000-4000-8000-000000000001'

    toolchain_id, service_id = guid('aaaaaaaa'), guid('eeeeeeee')
    crn = f'crn:v1:bluemix:public:toolchain:{region}:a/{"a" * 32}:{toolchain_id}::'
    toolchains = f'/toolchain/v2/toolchains/{toolchain_id}'
    created = '2025-01-01T00:00:00Z'
    toolchain = {'id': toolchain_id, 'name': 'delivery', 'description': 'Delivers ${service} to %{region}', 'account_id': 'a' * 32,
                 'location': region, 'resource_group_id': group, 'crn': crn, 'href': f'https://{devops}{toolchains}',
                 'ui_href': 'https://cloud.ibm.com/devops/toolchains/' + toolchain_id, 'created_at': created, 'updated_at': created,
                 'created_by': 'IBMid-1'}

    def tool(prefix, kind, parameters):
        tool_id = guid(prefix)
        return {'id': tool_id, 'resource_group_id': group, 'crn': f'{crn[:-1]}tool:{tool_id}', 'tool_type_id': kind,
                'toolchain_id': toolchain_id, 'toolchain_crn': crn, 'href': f'https://{devops}{toolchains}/tools/{tool_id}',
                'referent': {'ui_href': 'https://cloud.ibm.com/devops'}, 'updated_at': created, 'parameters': parameters,
                'state': 'configured'}

    repository = 'https://github.com/example/service'
    pipeline_tool = tool('bbbbbbb1', 'pipeline', {'name': 'deploy', 'type': 'tekton'})
    tools = [
        pipeline_tool,
        tool('bbbbbbb2', 'githubconsolidated', {
            'git_id': 'github', 'type': 'link', 'repo_url': repository, 'repo_name': 'service', 'owner_id': 'example', 'private_repo': False,
            'blind_connection': False, 'auto_init': False, 'enable_traceability': False, 'has_issues': True, 'auth_type': 'oauth',
            'api_root_url': 'https://api.github.com', 'root_url': 'https://github.com', 'default_branch': 'main'}),
        tool('bbbbbbb3', 'customtool', {'type': 'dashboard', 'lifecyclePhase': 'MANAGE', 'name': 'dashboard',
                                        'dashboard_url': 'https://dashboard.example.test/?team=${team}'}),
    ]
    pipeline_id = pipeline_tool['id']
    pipelines = f'/pipeline/v2/tekton_pipelines/{pipeline_id}'
    linked = {'url': repository, 'branch': 'main', 'tool': {'id': tools[1]['id']}}
    definition = {'id': guid('ccccccc1'), 'source': {'type': 'git', 'properties': {**linked, 'path': '.tekton'}}}
    # IBM Cloud returns a hash of a secret, unless it is a reference.
    hashed = 'hash:SHA3-512:' + '0' * 128
    properties = [
        {'name': 'region', 'type': 'text', 'value': '${REGION}'},
        {'name': 'repository', 'type': 'integration', 'value': tools[1]['id'], 'path': 'parameters.repo_url'},
        {'name': 'size', 'type': 'single_select', 'value': 'small', 'enum': ['small', 'large']},
        {'name': 'token', 'type': 'secure', 'value': '{vault::vault.team.token}'},
        {'name': 'hashed-token', 'type': 'secure', 'value': hashed},
    ]
    flags = {'event_listener': 'listener', 'enabled': True, 'favorite': False, 'limit_waiting_runs': False, 'tags': [],
             'enable_events_from_forks': False, 'disable_draft_events': False}
    nightly = {'id': guid('ddddddd1'), 'type': 'timer', 'name': 'nightly', **flags, 'cron': '0 4 * * *', 'timezone': 'UTC',
               'properties': [{'name': 'depth', 'type': 'text', 'value': '0'}]}
    merge = {'id': guid('ddddddd2'), 'type': 'scm', 'name': 'merge', **flags, 'max_concurrent_runs': 1, 'events': ['push'],
             'source': {'type': 'git', 'properties': {**linked, 'blind_connection': False}}, 'properties': []}
    webhook = {'id': guid('ddddddd3'), 'type': 'generic', 'name': 'webhook', **flags,
               'secret': {'type': 'token_matches', 'value': hashed, 'source': 'header', 'key_name': 'X-Token'}, 'properties': []}
    triggers = [nightly, merge, webhook]
    pipeline = {'id': pipeline_id, 'name': 'deploy', 'status': 'configured', 'resource_group': {'id': group},
                'toolchain': {'id': toolchain_id, 'crn': crn}, 'definitions': [definition], 'properties': properties, 'triggers': triggers,
                'worker': {'id': 'public', 'name': 'IBM Managed workers', 'type': 'public'}, 'runs_url': 'https://cloud.ibm.com/devops/runs',
                'created_at': created, 'updated_at': created, 'build_number': 0, 'next_build_number': 1, 'enable_notifications': False,
                'enable_partial_cloning': False, 'enabled': True}
    reads = {toolchains: toolchain, pipelines: pipeline, f'{pipelines}/definitions/{definition["id"]}': definition,
             **{f'{toolchains}/tools/{t["id"]}': t for t in tools},
             **{f'{pipelines}/properties/{p["name"]}': p for p in properties},
             **{f'{pipelines}/triggers/{t["id"]}': t for t in triggers},
             f'{pipelines}/triggers/{nightly["id"]}/properties/depth': nightly['properties'][0]}
    lists = {
        (catalog, '/api/v1/'): {'offset': 0, 'count': 1, 'resource_count': 1,
                                'resources': [{'id': service_id, 'name': 'toolchain', 'kind': 'service'}]},
        (controller, '/v2/resource_instances'): {'rows_count': 1, 'resources': [
            {'id': crn, 'guid': toolchain_id, 'crn': crn, 'name': 'delivery', 'region_id': region, 'resource_group_id': group}]},
        (devops, toolchains + '/tools'): {'limit': 150, 'total_count': len(tools), 'first': {'href': f'https://{devops}{toolchains}/tools'},
                                          'last': {'href': f'https://{devops}{toolchains}/tools'}, 'tools': tools},
    }

    def route(method, host, path, query, headers, body):
        if host not in (catalog, controller, search, devops):
            return base['route'](method, host, path, query, headers, body)
        if headers.get('Authorization') != f'Bearer {token}':
            return None
        if (host, path) == (search, '/v3/resources/search') and method == 'POST' and toolchain_id in json.loads(body)['query']:
            return 200, {'items': [{'crn': crn, 'tags': ['environment:prod']}]}
        if method != 'GET':
            return None
        if (host, path) in lists:
            return 200, lists[host, path]
        return (200, reads[path]) if host == devops and path in reads else None

    expected = {
        'ibm_cd_toolchain': [toolchain_id],
        'ibm_cd_toolchain_tool_custom': [f'{toolchain_id}/{tools[2]["id"]}'],
        'ibm_cd_toolchain_tool_githubconsolidated': [f'{toolchain_id}/{tools[1]["id"]}'],
        'ibm_cd_toolchain_tool_pipeline': [f'{toolchain_id}/{pipeline_id}'],
        'ibm_cd_tekton_pipeline': [pipeline_id],
        'ibm_cd_tekton_pipeline_definition': [f'{pipeline_id}/{definition["id"]}'],
        'ibm_cd_tekton_pipeline_property': sorted(f'{pipeline_id}/{name}' for name in ('region', 'repository', 'size', 'token')),
        'ibm_cd_tekton_pipeline_trigger': sorted(f'{pipeline_id}/{t["id"]}' for t in (nightly, merge)),
        'ibm_cd_tekton_pipeline_trigger_property': [f'{pipeline_id}/{nightly["id"]}/depth'],
    }
    return {
        **base, 'args': [key, f'--region={region}', '--resources=ibm_cd_toolchain'],
        'hosts': [*base['hosts'], catalog, controller, search, devops],
        'discovery': [path for _, path in lists] + [pipelines], 'expected': expected, 'route': route,
        # No plan contains the hashed secrets, but the import reads them.
        'reads': [path for path in reads if not path.endswith(('/hashed-token', '/' + webhook['id']))],
    }
