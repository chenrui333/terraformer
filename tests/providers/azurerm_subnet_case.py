# SPDX-License-Identifier: Apache-2.0
"""A routed application subnet with a NAT gateway, NSG, and split child resources."""
import re

from azurerm_case import BASE, GROUP_ID, GROUP_LIST, arm_case, managed


def case(key):
    network = GROUP_ID + '/providers/Microsoft.Network/'
    listing = BASE + '/providers/Microsoft.Network/'
    vnets = network + 'virtualNetworks'
    vnet = {'name': 'fixture-vnet', 'id': vnets + '/fixture-vnet', 'type': 'Microsoft.Network/virtualNetworks'}
    subnets = vnet['id'] + '/subnets'
    subnet_id = subnets + '/apps'
    tables = network + 'routeTables'
    table_id = tables + '/apps-rt'
    routes = table_id + '/routes'
    groups = network + 'networkSecurityGroups'
    group_id = groups + '/apps-nsg'
    rules = group_id + '/securityRules'
    nat_id = network + 'natGateways/egress'
    subnet = {'id': subnet_id, 'name': 'apps', 'type': 'Microsoft.Network/virtualNetworks/subnets',
              'properties': {'provisioningState': 'Succeeded', 'addressPrefix': '10.48.1.0/24',
                             'defaultOutboundAccess': False, 'privateEndpointNetworkPolicies': 'Disabled',
                             'privateLinkServiceNetworkPolicies': 'Enabled', 'networkSecurityGroup': {'id': group_id},
                             'routeTable': {'id': table_id}, 'natGateway': {'id': nat_id}}}
    route = {'name': 'onprem', 'id': routes + '/onprem', 'type': 'Microsoft.Network/routeTables/routes',
             'properties': {'provisioningState': 'Succeeded', 'addressPrefix': '10.60.0.0/16',
                            'nextHopType': 'VirtualAppliance', 'nextHopIpAddress': '10.48.0.4'}}
    table = {'id': table_id, 'name': 'apps-rt', 'type': 'Microsoft.Network/routeTables', 'location': 'eastus',
             'properties': {'provisioningState': 'Succeeded', 'disableBgpRoutePropagation': True,
                            'routes': [route], 'subnets': [{'id': subnet_id}]}}
    rule = {'id': rules + '/allow-tls', 'type': 'Microsoft.Network/networkSecurityGroups/securityRules',
            'name': 'allow-tls', 'properties': {'priority': 100, 'direction': 'Inbound', 'access': 'Allow',
                'protocol': 'Tcp', 'sourceAddressPrefix': '10.60.0.0/16', 'destinationAddressPrefix': '10.48.1.0/24',
                'sourcePortRange': '*', 'destinationPortRange': '443', 'provisioningState': 'Succeeded'}}
    group = {'id': group_id, 'name': 'apps-nsg', 'type': 'Microsoft.Network/networkSecurityGroups', 'location': 'eastus',
             'properties': {'provisioningState': 'Succeeded', 'securityRules': [rule], 'subnets': [{'id': subnet_id}]}}
    version = '2025-05-01'

    def node(collection):
        return managed({'id': f'{network}{collection}/nodes', 'name': 'nodes'})

    links = {'azurerm_subnet_network_security_group_association': ('network_security_group_id', group_id),
             'azurerm_subnet_route_table_association': ('route_table_id', table_id),
             'azurerm_subnet_nat_gateway_association': ('nat_gateway_id', nat_id)}
    result = arm_case(
        ['--resources=subnet,network_security_group,route_table'],
        {listing + 'virtualNetworks': (version, [managed(vnet), vnet]), subnets: (version, [subnet]), **GROUP_LIST,
         listing + 'ServiceEndpointPolicies': (version, [node('serviceEndpointPolicies')]),
         listing + 'routeTables': (version, [managed(table), table]), routes: (version, [route]),
         listing + 'routeFilters': (version, [node('routeFilters')]),
         listing + 'networkSecurityGroups': (version, [managed(group), group]), rules: (version, [rule])},
        '2025-07-01', [subnet, table, route, group, rule],
        {'azurerm_subnet': [subnet_id], 'azurerm_network_security_group': [group_id],
         'azurerm_network_security_rule': [rule['id']], 'azurerm_route_table': [table_id],
         'azurerm_route': [route['id']], **{kind: [subnet_id] for kind in links}},
    )

    def verify(kind, attrs):
        if kind in links:
            field, target = links[kind]
            if attrs['subnet_id'] != subnet_id or attrs[field] != target:
                raise RuntimeError('incorrect subnet association')
        return attrs['id']

    def check_hcl(files):
        # Inline children are computed when omitted. Writing them as well as
        # the split resources would give one route or rule two owners.
        for name, block in (('route_table', 'route'), ('network_security_group', 'security_rule')):
            for path, text in files.items():
                if path.endswith(f'/{name}.tf') and re.search(rf'^\s+{block}\s*(=\s*\[|\{{)', text, re.M):
                    raise RuntimeError(f'{name} duplicates split {block} resources')
        text = ''.join(files.values())
        for value in ('10.60.0.0/16', '10.48.0.4', '443'):
            if f'"{value}"' not in text:
                raise RuntimeError(f'lost route or rule configuration: {value}')

    result['identity'] = verify
    result['check_hcl'] = check_hcl
    return result
