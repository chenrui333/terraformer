# SPDX-License-Identifier: Apache-2.0
"""Private zones and links, without auto-registered records or the zone that a private AKS cluster owns."""
from azurerm_case import BASE, GROUP, GROUP_ID, arm_case

GROUPS = [{'id': GROUP_ID, 'name': GROUP, 'type': 'Microsoft.Resources/resourceGroups', 'location': 'eastus'},
          {'id': BASE + '/resourceGroups/MC_apps_prod_eastus', 'name': 'MC_apps_prod_eastus', 'location': 'eastus',
           'type': 'Microsoft.Resources/resourceGroups',
           'managedBy': GROUP_ID + '/providers/Microsoft.ContainerService/managedClusters/prod'}]


def case(key):
    version = '2024-06-01'

    def zone(group, name):
        return {'id': f'{group["id"]}/providers/Microsoft.Network/privateDnsZones/{name}', 'name': name,
                'type': 'Microsoft.Network/privateDnsZones', 'location': 'global', 'properties': {
                    'numberOfRecordSets': 4, 'maxNumberOfRecordSets': 25000, 'maxNumberOfVirtualNetworkLinks': 1000,
                    'maxNumberOfVirtualNetworkLinksWithRegistration': 100, 'provisioningState': 'Succeeded'}}

    corp = zone(GROUPS[0], 'corp.example.org')
    cluster = zone(GROUPS[1], '0b1c2d3e.privatelink.eastus.azmk8s.io')
    root = corp['id']

    def record(kind, label, registered=False, **data):
        return {'id': f'{root}/{kind}/{label}', 'name': label, 'type': 'Microsoft.Network/privateDnsZones/' + kind,
                'properties': {'ttl': 300, 'fqdn': f'{label}.corp.example.org.', 'isAutoRegistered': registered, **data}}

    soa = record('SOA', '@', soaRecord={
        'email': 'azureprivatedns-host.microsoft.com', 'expireTime': 2419200, 'host': 'azureprivatedns.net',
        'minimumTtl': 10, 'refreshTime': 3600, 'retryTime': 300, 'serialNumber': 1})
    vm = record('A', 'vm-0001', registered=True, aRecords=[{'ipv4Address': '10.48.1.77'}])
    api = record('A', 'api', aRecords=[{'ipv4Address': '10.48.1.20'}], metadata={'owner': 'platform'})
    docs = record('CNAME', 'docs', cnameRecord={'cname': 'api.corp.example.org'})
    link = {'id': root + '/virtualNetworkLinks/hub', 'name': 'hub', 'location': 'global',
            'type': 'Microsoft.Network/privateDnsZones/virtualNetworkLinks', 'properties': {
                'virtualNetwork': {'id': GROUP_ID + '/providers/Microsoft.Network/virtualNetworks/fixture-vnet'},
                'registrationEnabled': True, 'resolutionPolicy': 'Default', 'virtualNetworkLinkState': 'Completed',
                'provisioningState': 'Succeeded'}}
    fixture = arm_case(
        ['--resources=private_dns'],
        {f'{BASE}/providers/Microsoft.Network/privateDnsZones': (version, [cluster], [corp]),
         BASE + '/resourcegroups': ('2025-04-01', GROUPS[:1], GROUPS[1:]),
         root + '/aLL': (version, [soa, vm], [api, docs]), root + '/virtualNetworkLinks': (version, [link])},
        version, [corp, soa, api, docs, link],
        {'azurerm_private_dns_zone': [f'{root}|corp.example.org'],
         'azurerm_private_dns_a_record': [f'{api["id"]}|{root}|10.48.1.20'],
         'azurerm_private_dns_cname_record': [f'{docs["id"]}|{root}|api.corp.example.org'],
         'azurerm_private_dns_zone_virtual_network_link': [f'{link["id"]}|{root}|True']})

    def identity(kind, attrs):
        if kind == 'azurerm_private_dns_zone':
            return f'{attrs["id"]}|{attrs["name"]}'
        value = {'azurerm_private_dns_a_record': lambda: ','.join(attrs['records']),
                 'azurerm_private_dns_cname_record': lambda: attrs['record'],
                 'azurerm_private_dns_zone_virtual_network_link': lambda: str(attrs['registration_enabled'])}[kind]()
        return f'{attrs["id"]}|{attrs["private_dns_zone_id"]}|{value}'

    fixture['identity'] = identity
    return fixture
