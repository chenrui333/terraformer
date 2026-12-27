# SPDX-License-Identifier: Apache-2.0
"""A Linux web app without a health check."""
from azurerm_case import ARM, BASE, GROUP_ID, GROUP_LIST, arm_case, managed


def case(key):
    listing, version = '2026-08-01', '2023-12-01'
    site_id = GROUP_ID + '/providers/Microsoft.Web/sites/fixture-shop'
    plan_id = GROUP_ID + '/providers/Microsoft.Web/serverFarms/fixture-plan'
    kind = 'Microsoft.Web/sites'
    site = {'id': site_id, 'name': 'fixture-shop', 'type': kind, 'kind': 'app,linux', 'location': 'eastus', 'properties': {
        'serverFarmId': plan_id, 'enabled': True, 'httpsOnly': True, 'clientAffinityEnabled': False, 'clientCertEnabled': False,
        'clientCertMode': 'Required', 'defaultHostName': 'fixture-shop.azurewebsites.net', 'keyVaultReferenceIdentity': 'SystemAssigned',
        'publicNetworkAccess': 'Enabled', 'outboundIpAddresses': '192.0.2.1', 'possibleOutboundIpAddresses': '192.0.2.1,192.0.2.2'}}

    def child(path, name='config', **properties):
        return {'id': f'{site_id}/{name}/{path}', 'name': path, 'type': f'{kind}/{name}', 'properties': properties}

    web = child('web', alwaysOn=True, linuxFxVersion='NODE|22-lts', http20Enabled=True, ftpsState='Disabled', loadBalancing='LeastRequests',
                managedPipelineMode='Integrated', minTlsVersion='1.2', scmMinTlsVersion='1.2', numberOfWorkers=1, scmType='None',
                use32BitWorkerProcess=False, webSocketsEnabled=False, ipSecurityRestrictionsDefaultAction='Allow',
                scmIpSecurityRestrictionsDefaultAction='Allow', scmIpSecurityRestrictionsUseMain=False, vnetRouteAllEnabled=False,
                remoteDebuggingEnabled=False, localMySqlEnabled=False)
    logs = child('logs', applicationLogs={'fileSystem': {'level': 'Off'}}, detailedErrorMessages={'enabled': False},
                 failedRequestsTracing={'enabled': False}, httpLogs={'fileSystem': {'enabled': False}})
    policies = [child(name, 'basicPublishingCredentialsPolicies', allow=False) for name in ('ftp', 'scm')]
    settings = {'authsettings': {'enabled': False, 'configVersion': 'v1'}, 'backup': None, 'appSettings': {}, 'azurestorageaccounts': {},
                'connectionStrings': {}, 'publishingcredentials': {'publishingUserName': '$fixture-shop'}}
    fixture = arm_case(
        ['--resources=app_service'],
        {BASE + '/providers/Microsoft.Web/sites': (listing, [managed(site)], [site]), **GROUP_LIST},
        version, [site, web, logs, child('slotConfigNames'), *policies], {'azurerm_linux_web_app': [site_id]},
        actions={f'{site_id}/config/{name}/list': (version, {'properties': properties} if properties is not None else {})
                 for name, properties in settings.items()})
    inventory = fixture['route']

    def route(method, host, path, query, headers, body):
        if (method, host, path.lower()) == ('GET', ARM, plan_id.lower()) and query.get('api-version') == [listing]:
            return 200, {'id': plan_id, 'name': 'fixture-plan', 'kind': 'linux', 'location': 'eastus'}
        # AzureRM polls the credentials once and ignores that there is no operation.
        if (method, host, path) == ('GET', ARM, f'{site_id}/config/publishingcredentials'):
            return 404, {'error': {'code': 'NotFound', 'message': 'No operation'}}
        return inventory(method, host, path, query, headers, body)

    fixture['route'] = route
    return fixture
