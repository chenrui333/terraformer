# SPDX-License-Identifier: Apache-2.0
"""A subscription-scoped managed disk inventory, refreshed by full ARM ID."""
from azurerm_case import BASE, GROUP_ID, GROUP_LIST, arm_case, managed


def case(key):
    collection = '/providers/Microsoft.Compute/disks'
    identity = GROUP_ID + collection + '/fixture-data'
    disk = {'id': identity, 'name': 'fixture-data', 'type': 'Microsoft.Compute/disks',
            'location': 'eastus', 'sku': {'name': 'StandardSSD_LRS', 'tier': 'Standard'},
            'tags': {'role': 'data'}, 'properties': {
                'provisioningState': 'Succeeded', 'diskState': 'Unattached', 'diskSizeGB': 128,
                'creationData': {'createOption': 'Empty'}, 'networkAccessPolicy': 'DenyAll',
                'publicNetworkAccess': 'Disabled', 'encryption': {'type': 'EncryptionAtRestWithPlatformKey'}}}
    return arm_case(
        ['--resources=disk'],
        {BASE + collection: ('2026-03-02', [managed(disk), disk]), **GROUP_LIST},
        '2023-04-02', [disk],
        {'azurerm_managed_disk': [identity]},
    )
