# SPDX-License-Identifier: Apache-2.0
"""A general-purpose account without a change feed. A cluster owns the other account."""
from azurerm_case import BASE, GROUP_ID, GROUP_LIST, arm_case, managed


def case(key):
    version = '2025-08-01'
    accounts = '/providers/Microsoft.Storage/storageAccounts'
    account_id = GROUP_ID + accounts + '/fixturestore'
    kind = 'Microsoft.Storage/storageAccounts'
    account = {'id': account_id, 'name': 'fixturestore', 'kind': 'StorageV2', 'type': kind, 'location': 'eastus',
               'sku': {'name': 'Standard_LRS', 'tier': 'Standard'}, 'properties': {
                   'provisioningState': 'Succeeded', 'accessTier': 'Hot', 'minimumTlsVersion': 'TLS1_2', 'primaryLocation': 'eastus',
                   'supportsHttpsTrafficOnly': True, 'allowBlobPublicAccess': False, 'allowCrossTenantReplication': False,
                   'allowSharedKeyAccess': True, 'publicNetworkAccess': 'Enabled',
                   'networkAcls': {'bypass': 'AzureServices', 'defaultAction': 'Allow', 'ipRules': [], 'virtualNetworkRules': []},
                   'encryption': {'keySource': 'Microsoft.Storage', 'services': {
                       'blob': {'enabled': True, 'keyType': 'Account'}, 'file': {'enabled': True, 'keyType': 'Account'}}},
                   'primaryEndpoints': {name: f'https://fixturestore.{name}.core.windows.net/'
                                        for name in ('blob', 'dfs', 'file', 'queue', 'table')}}}

    def child(path, **properties):
        return {'id': f'{account_id}/{path}/default', 'name': 'default', 'type': f'{kind}/{path}', 'properties': properties}

    blob = child('blobServices', cors={'corsRules': []}, deleteRetentionPolicy={'enabled': True, 'days': 7, 'allowPermanentDelete': False},
                 containerDeleteRetentionPolicy={'enabled': False})
    file = child('fileServices', cors={'corsRules': []}, shareDeleteRetentionPolicy={'enabled': True, 'days': 7})
    migration = child('accountMigrations', targetSkuName='', migrationStatus='')
    return arm_case(['--resources=storage_account'],
                    {BASE + accounts: ('2026-09-01', [managed(account)], [account]), **GROUP_LIST},
                    dict.fromkeys(('storageAccounts', 'blobServices', 'fileServices', 'accountMigrations'), version),
                    [account, blob, file, migration], {'azurerm_storage_account': [account_id]},
                    actions={account_id + '/listKeys': (version, {'keys': []})})
