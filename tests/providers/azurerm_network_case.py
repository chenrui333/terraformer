# SPDX-License-Identifier: Apache-2.0
"""Azure virtual network and a static public address allocated from a prefix."""
from azurerm_case import BASE, GROUP_ID, GROUP_LIST, arm_case, managed


def case(key):
    network = GROUP_ID + '/providers/Microsoft.Network/'
    listing = BASE + '/providers/Microsoft.Network/'
    vnets = network + 'virtualNetworks'
    prefixes = network + 'publicIPPrefixes'
    addresses = network + 'publicIPAddresses'
    vnet_id = vnets + '/fixture-vnet'
    prefix_id = prefixes + '/fixture-prefix'
    ip_id = addresses + '/fixture-ip'
    # The VNet read includes an existing subnet, not a second resource to own.
    subnet = {'id': vnet_id + '/subnets/apps', 'name': 'apps',
              'properties': {'addressPrefix': '10.48.1.0/24', 'defaultOutboundAccess': False,
                             'privateEndpointNetworkPolicies': 'Disabled',
                             'privateLinkServiceNetworkPolicies': 'Enabled'}}
    vnet = {'id': vnet_id, 'name': 'fixture-vnet', 'type': 'Microsoft.Network/virtualNetworks',
            'location': 'eastus', 'properties': {
                'provisioningState': 'Succeeded', 'addressSpace': {'addressPrefixes': ['10.48.0.0/16']},
                'dhcpOptions': {'dnsServers': ['10.48.1.4']}, 'subnets': [subnet],
                'flowTimeoutInMinutes': 10, 'privateEndpointVNetPolicies': 'Disabled'}}
    sku = {'name': 'Standard', 'tier': 'Regional'}
    prefix = {'id': prefix_id, 'name': 'fixture-prefix', 'type': 'Microsoft.Network/publicIPPrefixes',
              'location': 'eastus', 'sku': sku, 'properties': {
                  'provisioningState': 'Succeeded', 'publicIPAddressVersion': 'IPv4',
                  'ipPrefix': '192.0.2.0/28', 'prefixLength': 28, 'publicIPAddresses': [{'id': ip_id}]}}
    ip = {'id': ip_id, 'name': 'fixture-ip', 'type': 'Microsoft.Network/publicIPAddresses',
          'location': 'eastus', 'sku': sku, 'properties': {
              'provisioningState': 'Succeeded', 'publicIPAddressVersion': 'IPv4',
              'publicIPAllocationMethod': 'Static', 'publicIPPrefix': {'id': prefix_id},
              'ipAddress': '192.0.2.7', 'idleTimeoutInMinutes': 10}}
    return arm_case(
        ['--resources=virtual_network,public_ip'],
        {listing + 'virtualNetworks': ('2025-05-01', [managed(vnet), vnet]), **GROUP_LIST,
         listing + 'publicIPPrefixes': ('2025-05-01', [managed(prefix), prefix]),
         listing + 'publicIPAddresses': ('2025-05-01', [managed(ip), ip])},
        '2025-07-01', [vnet, prefix, ip],
        {'azurerm_virtual_network': [vnet_id], 'azurerm_public_ip_prefix': [prefix_id],
         'azurerm_public_ip': [ip_id]},
    )
