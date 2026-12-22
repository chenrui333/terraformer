# SPDX-License-Identifier: Apache-2.0
"""ARM container discovery must follow both account and container nextLinks."""
from azurerm_case import BASE, GROUP_ID, GROUP_LIST, arm_case, managed


def case(key):
    accounts = GROUP_ID + '/providers/Microsoft.Storage/storageAccounts'
    account_id = accounts + '/fixturestore'
    containers = account_id + '/blobServices/default/containers'
    container_id = containers + '/assets'
    files = {'id': accounts + '/fixturefiles', 'name': 'fixturefiles', 'kind': 'FileStorage',
             'type': 'Microsoft.Storage/storageAccounts', 'location': 'eastus'}
    account = {'id': account_id, 'name': 'fixturestore', 'kind': 'StorageV2',
               'type': 'Microsoft.Storage/storageAccounts', 'location': 'eastus',
               'sku': {'name': 'Standard_LRS', 'tier': 'Standard'},
               'properties': {'provisioningState': 'Succeeded', 'primaryEndpoints': {
                   'blob': 'https://fixturestore.blob.core.windows.net/'}}}
    reserved = [{'id': containers + '/' + name, 'name': name} for name in ('$logs', '$root')]
    container = {'id': container_id, 'name': 'assets', 'type': 'Microsoft.Storage/storageAccounts/blobServices/containers',
                 'properties': {'publicAccess': 'None', 'metadata': {'category': 'images'},
                                'defaultEncryptionScope': 'fixturescope', 'denyEncryptionScopeOverride': True,
                                'hasImmutabilityPolicy': False, 'hasLegalHold': False}}
    # AzureRM also reads the account to derive the container URL, but its
    # resource identity is the ARM path and no data-plane request is needed.
    return arm_case(
        ['--resources=storage_container'],
        {BASE + '/providers/Microsoft.Storage/storageAccounts': ('2026-09-01', [files], [managed(account), account]), **GROUP_LIST,
         containers: ('2026-09-01', reserved, [container])},
        '2025-08-01', [container, account],
        {'azurerm_storage_container': [container_id]},
    )
