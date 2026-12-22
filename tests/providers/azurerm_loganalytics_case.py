# SPDX-License-Identifier: Apache-2.0
"""Workspaces without the default one per region, and without the shared keys that AzureRM reads."""
from azurerm_case import BASE, GROUP_ID, GROUP_LIST, SUBSCRIPTION, arm_case, managed


def case(key):
    provider = '/providers/Microsoft.OperationalInsights/workspaces'

    def workspace(root, name, **properties):
        return {'id': f'{root}{provider}/{name}', 'name': name, 'location': 'eastus',
                'type': 'Microsoft.OperationalInsights/workspaces', 'tags': {'environment': 'qualification'}, 'properties': {
                    'provisioningState': 'Succeeded', 'customerId': '77777777-7777-4777-8777-777777777777',
                    'sku': {'name': 'PerGB2018'}, 'retentionInDays': 30, 'workspaceCapping': {'dailyQuotaGb': -1.0},
                    'publicNetworkAccessForIngestion': 'Enabled', 'publicNetworkAccessForQuery': 'Enabled',
                    'features': {'enableLogAccessUsingOnlyResourcePermissions': True, 'disableLocalAuth': False}, **properties}}

    audit = workspace(GROUP_ID, 'audit', retentionInDays=90, publicNetworkAccessForQuery='Disabled')
    apps = workspace(GROUP_ID, 'apps', workspaceCapping={'dailyQuotaGb': 2.5})
    default = workspace(BASE + '/resourceGroups/DefaultResourceGroup-EUS', f'DefaultWorkspace-{SUBSCRIPTION}-EUS')
    listed = {**audit, 'id': audit['id'].replace('/resourceGroups/', '/resourcegroups/').replace('Microsoft.OperationalInsights', 'microsoft.operationalinsights')}
    keys = ['fixture-primary-shared-key', 'fixture-secondary-shared-key']
    fixture = arm_case(
        ['--resources=log_analytics'], {BASE + provider: ('2023-09-01', [default, listed], [managed(apps), apps]), **GROUP_LIST}, '2025-07-01', [audit, apps],
        {'azurerm_log_analytics_workspace': [f'{apps["id"]}|PerGB2018|30|2.5|Enabled|None', f'{audit["id"]}|PerGB2018|90|-1|Disabled|None']},
        actions={w['id'] + '/sharedKeys': ('2020-08-01', dict(zip(('primarySharedKey', 'secondarySharedKey'), keys))) for w in (audit, apps)})
    fixture['sensitive'] += keys

    def identity(kind, attrs):
        return '|'.join(str(attrs[field]) for field in ('id', 'sku', 'retention_in_days', 'daily_quota_gb',
                                                        'internet_query_access_type', 'primary_shared_key'))

    fixture['identity'] = identity
    return fixture
