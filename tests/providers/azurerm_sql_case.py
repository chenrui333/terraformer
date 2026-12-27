# SPDX-License-Identifier: Apache-2.0
"""Typed Azure SQL child discovery without taking ownership of server credentials."""
from azurerm_case import BASE, GROUP_ID, arm_case, managed


def case(key):
    servers = '/providers/Microsoft.Sql/servers'
    server_id = GROUP_ID + servers + '/fixture-sql'
    server = {'id': server_id, 'name': 'fixture-sql', 'location': 'eastus', 'type': 'Microsoft.Sql/servers'}
    rules = server_id + '/firewallRules'
    networks = server_id + '/virtualNetworkRules'
    pools = server_id + '/elasticPools'
    groups = server_id + '/failoverGroups'
    group_id = groups + '/fixture-dr'
    partner = GROUP_ID + servers + '/fixture-sql-standby'
    group = {'id': group_id, 'name': 'fixture-dr', 'type': 'Microsoft.Sql/servers/failoverGroups',
             'location': 'eastus', 'properties': {
                 'replicationRole': 'Primary', 'replicationState': 'CATCH_UP',
                 'databases': [server_id + '/databases/orders'],
                 'partnerServers': [{'id': partner, 'location': 'westus', 'replicationRole': 'Secondary'}],
                 'readOnlyEndpoint': {'failoverPolicy': 'Enabled'},
                 'readWriteEndpoint': {'failoverPolicy': 'Automatic', 'failoverWithDataLossGracePeriodMinutes': 120}}}
    manual = {**group, 'id': groups + '/fixture-manual', 'name': 'fixture-manual', 'properties': {
        **group['properties'], 'readWriteEndpoint': {'failoverPolicy': 'Manual'}}}
    firewall_id = rules + '/office'
    vnet_rule_id = networks + '/apps'
    pool_id = pools + '/fixture-pool'
    firewall = {'id': firewall_id, 'name': 'office', 'type': 'Microsoft.Sql/servers/firewallRules',
                'properties': {'startIpAddress': '198.51.100.10', 'endIpAddress': '198.51.100.14'}}
    subnet = GROUP_ID + '/providers/Microsoft.Network/virtualNetworks/fixture-vnet/subnets/apps'
    vnet_rule = {'id': vnet_rule_id, 'name': 'apps', 'type': 'Microsoft.Sql/servers/virtualNetworkRules',
                 'properties': {'state': 'Ready', 'virtualNetworkSubnetId': subnet,
                                'ignoreMissingVnetServiceEndpoint': False}}
    maintenance = BASE + '/providers/Microsoft.Maintenance/publicMaintenanceConfigurations/SQL_Default'
    pool = {'id': pool_id, 'name': 'fixture-pool', 'type': 'Microsoft.Sql/servers/elasticPools',
            'location': 'eastus', 'sku': {'name': 'GP_Gen5', 'tier': 'GeneralPurpose', 'family': 'Gen5', 'capacity': 2},
            'properties': {'state': 'Ready', 'licenseType': 'LicenseIncluded', 'zoneRedundant': False,
                           'maintenanceConfigurationId': maintenance, 'maxSizeBytes': 256 * 1024**3,
                           'perDatabaseSettings': {'minCapacity': 1, 'maxCapacity': 2}}}
    # Exact IDs need neither the resource groups nor the children of another server.
    return arm_case(
        ['--resources=database', '--filter=mssql_firewall_rule=' + firewall_id,
         '--filter=mssql_virtual_network_rule=' + vnet_rule_id, '--filter=mssql_elasticpool=' + pool_id,
         '--filter=mssql_failover_group=' + group_id + ':' + manual['id']],
        {BASE + servers: ('2021-02-01-preview', [managed(server), server]),
         rules: ('2020-11-01-preview', [firewall]),
         networks: ('2020-11-01-preview', [vnet_rule]), pools: ('2021-08-01-preview', [pool]),
         groups: ('2020-11-01-preview', [group, manual])},
        '2025-01-01', [firewall, vnet_rule, pool, group, manual],
        {'azurerm_mssql_firewall_rule': [firewall_id], 'azurerm_mssql_virtual_network_rule': [vnet_rule_id],
         'azurerm_mssql_elasticpool': [pool_id], 'azurerm_mssql_failover_group': [group_id, manual['id']]},
    )
