# SPDX-License-Identifier: Apache-2.0
"""Flexible Server metadata, never a server administrator or connection string."""
from azurerm_case import BASE, GROUP_ID, GROUP_LIST, arm_case, managed


def case(key):
    version = '2026-10-01'
    servers = GROUP_ID + '/providers/Microsoft.DBforPostgreSQL/flexibleServers'
    server_id = servers + '/fixture-pg'
    server = {'id': server_id, 'name': 'fixture-pg', 'location': 'eastus',
              'type': 'Microsoft.DBforPostgreSQL/flexibleServers',
              'properties': {'state': 'Ready', 'version': '16', 'network': {'publicNetworkAccess': 'Enabled'}}}
    stopped = dict(server, id=servers + '/paused', name='paused', properties={'state': 'Stopped'})
    databases = server_id + '/databases'
    rules = server_id + '/firewallRules'
    db = {'id': databases + '/orders', 'type': server['type'] + '/databases', 'name': 'orders',
          'properties': {'charset': 'UTF8', 'collation': 'C'}}
    reserved = [dict(db, id=databases + '/' + name, name=name) for name in ('postgres', 'azure_sys', 'azure_maintenance')]
    rule = {'id': rules + '/office', 'type': server['type'] + '/firewallRules', 'name': 'office',
            'properties': {'startIpAddress': '198.51.100.10', 'endIpAddress': '198.51.100.14'}}
    result = arm_case(
        ['--resources=postgresql_flexible'],
        {BASE + '/providers/Microsoft.DBforPostgreSQL/flexibleServers': (version, [stopped], [managed(server), server]), **GROUP_LIST,
         databases: (version, reserved, [db]), rules: (version, [rule])},
        version, [db, rule], {'azurerm_postgresql_flexible_server_database': [db['id']],
                              'azurerm_postgresql_flexible_server_firewall_rule': [rule['id']]},
    )

    def verify(kind, attrs):
        if attrs['server_id'] != server_id:
            raise RuntimeError('PostgreSQL child lost its server ID')
        return attrs['id']

    result['identity'] = verify
    return result
