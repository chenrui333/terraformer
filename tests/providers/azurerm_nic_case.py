# SPDX-License-Identifier: Apache-2.0
"""Network interfaces that users own, not those of a private endpoint or an AKS node group."""
from azurerm_case import BASE, GROUP_ID, arm_case
from azurerm_privatedns_case import GROUPS


def case(key):
    network = '/providers/Microsoft.Network/'
    subnet = GROUP_ID + network + 'virtualNetworks/fixture-vnet/subnets/apps'

    def interface(root, name, address, **properties):
        return {'id': f'{root}{network}networkInterfaces/{name}', 'name': name, 'location': 'eastus',
                'type': 'Microsoft.Network/networkInterfaces', 'tags': {'environment': 'qualification'}, 'properties': {
                    'provisioningState': 'Succeeded', 'enableAcceleratedNetworking': True, 'enableIPForwarding': False,
                    'macAddress': '00-0D-3A-00-00-01', 'dnsSettings': {'dnsServers': ['10.48.1.4'], 'appliedDnsServers': []},
                    'ipConfigurations': [{'name': 'primary', 'properties': {
                        'primary': True, 'privateIPAddress': address, 'privateIPAllocationMethod': 'Static',
                        'privateIPAddressVersion': 'IPv4', 'subnet': {'id': subnet}}}], **properties}}

    first, second = interface(GROUP_ID, 'app-0', '10.48.1.10'), interface(GROUP_ID, 'app-1', '10.48.1.11')
    endpoint = interface(GROUP_ID, 'vault-pe.nic.0b1c2d3e', '10.48.1.30',
                         privateEndpoint={'id': f'{GROUP_ID}{network}privateEndpoints/vault-pe'})
    node = interface(GROUPS[1]['id'], 'aks-node-nic', '10.48.1.40')
    fixture = arm_case(
        ['--resources=network_interface'],
        {f'{BASE}{network}networkInterfaces': ('2025-05-01', [endpoint, first], [node, second]),
         BASE + '/resourcegroups': ('2025-04-01', GROUPS)},
        '2023-09-01', [first, second],
        {'azurerm_network_interface': [f'{first["id"]}|{subnet}|10.48.1.10|Static|True', f'{second["id"]}|{subnet}|10.48.1.11|Static|True']})

    def identity(kind, attrs):
        ip = attrs['ip_configuration'][0]
        return '|'.join([attrs['id'], ip['subnet_id'], ip['private_ip_address'], ip['private_ip_address_allocation'],
                         str(attrs['accelerated_networking_enabled'])])

    fixture['identity'] = identity
    return fixture
