# SPDX-License-Identifier: Apache-2.0
"""Vault settings only. AzureRM also asks the data plane for certificate contacts, but never for a secret."""
from azuread_case import LOGIN, TENANT, access_token, exchange
from azurerm_case import BASE, GROUP_ID, GROUP_LIST, arm_case, managed

VAULT_API = 'https://vault.azure.net'


def case(key):
    def vault(name, **properties):
        return {'id': f'{GROUP_ID}/providers/Microsoft.KeyVault/vaults/{name}', 'name': name, 'location': 'eastus',
                'type': 'Microsoft.KeyVault/vaults', 'tags': {'environment': 'qualification'}, 'properties': {
                    'tenantId': TENANT, 'sku': {'family': 'A', 'name': 'standard'}, 'vaultUri': f'https://{name}.vault.azure.net/',
                    'enabledForDeployment': False, 'enabledForDiskEncryption': True, 'enabledForTemplateDeployment': False,
                    'enableSoftDelete': True, 'softDeleteRetentionInDays': 30, 'enablePurgeProtection': True,
                    'provisioningState': 'Succeeded', 'accessPolicies': [], 'publicNetworkAccess': 'Enabled', **properties}}

    rbac = vault('fixture-rbac', enableRbacAuthorization=True, networkAcls={
        'bypass': 'AzureServices', 'defaultAction': 'Deny', 'ipRules': [{'value': '203.0.113.0/24'}],
        'virtualNetworkRules': [{'id': GROUP_ID + '/providers/Microsoft.Network/virtualNetworks/fixture-vnet/subnets/apps'}]})
    legacy = vault('fixture-policies', enableRbacAuthorization=False, accessPolicies=[{
        'tenantId': TENANT, 'objectId': '66666666-6666-4666-8666-666666666666',
        'permissions': {'secrets': ['Get', 'List'], 'keys': ['Get'], 'certificates': [], 'storage': []}}])
    vaults = [rbac, legacy]
    fixture = arm_case(
        ['--resources=keyvault'],
        {f'{BASE}/resources': ('2015-11-01', [{k: v[k] for k in ('id', 'name', 'type', 'location')} for v in vaults[:1]],
                               [{k: v[k] for k in ('id', 'name', 'type', 'location')} for v in [*vaults[1:], managed(legacy)]]), **GROUP_LIST},
        '2026-02-01', vaults,
        {'azurerm_key_vault': [f'{legacy["id"]}|False|30|Allow|66666666-6666-4666-8666-666666666666:Get,List',
                               f'{rbac["id"]}|True|30|Deny|']})
    hosts = [v['name'] + '.vault.azure.net' for v in vaults]
    token = access_token(VAULT_API)
    arm = fixture['route']

    def route(method, host, path, query, headers, body):
        if host in hosts:
            if (method, path) != ('GET', '/certificates/contacts'):
                return None
            if headers.get('Authorization') != 'Bearer ' + token:
                return 401, {'error': {'code': 'Unauthorized'}}, {
                    'WWW-Authenticate': f'Bearer authorization="https://{LOGIN}/{TENANT}", resource="{VAULT_API}"'}
            return 404, {'error': {'code': 'ContactsNotFound', 'message': 'Contacts not found'}}
        if host == LOGIN and method == 'POST':
            granted = exchange(method, path, body, {VAULT_API + '/.default': token})
            if granted is not None:
                return granted
        return arm(method, host, path, query, headers, body)

    def identity(kind, attrs):
        policies = ';'.join(f'{p["object_id"]}:{",".join(p["secret_permissions"])}' for p in attrs['access_policy'])
        return '|'.join([attrs['id'], str(attrs['rbac_authorization_enabled']), str(attrs['soft_delete_retention_days']),
                         attrs['network_acls'][0]['default_action'], policies])

    fixture.update(route=route, identity=identity)
    fixture['hosts'] += hosts
    fixture['sensitive'].append(token)
    fixture['reads'].append('/certificates/contacts')
    # AzureRM asks without a token first and takes the tenant from the challenge.
    fixture['optional_probes'] = {f'GET {host} /certificates/contacts': 'Key Vault authentication challenge' for host in hosts}
    return fixture
