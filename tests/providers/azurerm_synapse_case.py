# SPDX-License-Identifier: Apache-2.0
"""Managed private endpoints, which only the workspace itself lists."""
from azuread_case import LOGIN, access_token, exchange
from azurerm_case import BASE, GROUP_ID, arm_case


def case(key):
    version = '2021-06-01'
    synapse = '/providers/Microsoft.Synapse'
    name = 'fixture-analytics'
    host = f'{name}.dev.azuresynapse.net'
    workspace = {'id': f'{GROUP_ID}{synapse}/workspaces/{name}', 'name': name, 'type': 'Microsoft.Synapse/workspaces', 'location': 'eastus',
                 'properties': {'provisioningState': 'Succeeded', 'managedVirtualNetwork': 'default',
                                'connectivityEndpoints': {'dev': f'https://{host}', 'sql': f'{name}.sql.azuresynapse.net'}}}
    collection = '/managedVirtualNetworks/default/managedPrivateEndpoints'
    target = f'{GROUP_ID}/providers/Microsoft.Storage/storageAccounts/fixturelake'

    def endpoint(item, reserved, group):
        return {'name': item, 'type': 'Microsoft.Synapse/workspaces/managedVirtualNetworks/managedPrivateEndpoints', 'properties': {
            'privateLinkResourceId': target, 'groupId': group, 'provisioningState': 'Succeeded', 'isReserved': reserved,
            'fqdns': ['fixturelake.dfs.core.windows.net'], 'connectionState': {'status': 'Approved', 'description': '', 'actionsRequired': ''}}}

    lake, vault = endpoint('lake', False, 'dfs'), endpoint('lake-blob', False, 'blob')
    built_in = endpoint(f'synapse-ws-sql--{name}', True, 'sql')
    ids = [f"{workspace['id']}{collection}/{item['name']}" for item in (lake, vault)]
    empty = {f"{workspace['id']}/{child}": (api, []) for child, api in (
        ('sqlPools', version), ('bigDataPools', '2021-06-01-preview'), ('firewallRules', version))}
    fixture = arm_case(
        ['--resources=synapse', '--filter=Name=id;Value=' + ':'.join(f"'{i}'" for i in ids)],
        {BASE + synapse + '/workspaces': (version, [workspace]), **empty, BASE + synapse + '/privateLinkHubs': (version, [])},
        version, [], {'azurerm_synapse_managed_private_endpoint': ids})
    arm, scope = fixture['route'], 'https://dev.azuresynapse.net/.default'
    token = access_token('https://dev.azuresynapse.net')
    details = {f"{collection}/{item['name']}": item for item in (lake, vault)}

    def route(method, hostname, path, query, headers, body):
        if hostname == host:
            if method != 'GET' or headers.get('Authorization') != 'Bearer ' + token:
                return None
            if path == collection and query.get('api-version') == ['2020-12-01']:
                if query.get('page') == ['2']:
                    return 200, {'value': [vault]}
                return 200, {'value': [built_in, lake], 'nextLink': f'https://{host}{collection}?api-version=2020-12-01&page=2'}
            return (200, details[path]) if path in details else None
        return arm(method, hostname, path, query, headers, body) or (
            exchange(method, path, body, {scope: token}) if hostname == LOGIN else None)

    return dict(fixture, route=route, hosts=[*fixture['hosts'], host], sensitive=[*fixture['sensitive'], token],
                discovery=[*fixture['discovery'], collection], reads=list(details))
