# SPDX-License-Identifier: Apache-2.0
"""A database and a container that take their throughput from the account."""
from azurerm_case import ARM, BASE, GROUP_ID, GROUP_LIST, arm_case, managed


def case(key):
    listing, version = '2026-07-15', '2024-08-15'
    accounts = '/providers/Microsoft.DocumentDB/databaseAccounts'
    account_id = GROUP_ID + accounts + '/fixture-cosmos'
    kind = 'Microsoft.DocumentDB/databaseAccounts'
    account = {'id': account_id, 'name': 'fixture-cosmos', 'type': kind, 'kind': 'GlobalDocumentDB', 'location': 'eastus',
               'properties': {'databaseAccountOfferType': 'Standard', 'capabilities': []}}
    database_id = account_id + '/sqlDatabases/shop'
    container_id = database_id + '/containers/orders'
    database = {'id': database_id, 'name': 'shop', 'type': kind + '/sqlDatabases', 'properties': {'resource': {'id': 'shop'}}}
    container = {'id': container_id, 'name': 'orders', 'type': kind + '/sqlDatabases/containers', 'properties': {'resource': {
        'id': 'orders', 'partitionKey': {'paths': ['/customer'], 'kind': 'Hash'}, 'defaultTtl': -1,
        'indexingPolicy': {'automatic': True, 'indexingMode': 'consistent', 'includedPaths': [{'path': '/*'}],
                           'excludedPaths': [{'path': '/"_etag"/?'}]},
        'conflictResolutionPolicy': {'mode': 'LastWriterWins', 'conflictResolutionPath': '/_ts'}}}}
    fixture = arm_case(
        ['--resources=cosmosdb', '--filter=Type=cosmosdb_account;Name=id;Value=unselected'],
        {BASE + accounts: (listing, [managed(account)], [account]), **GROUP_LIST, account_id + '/sqlDatabases': (listing, [database]),
         database_id + '/containers': (listing, [container]), account_id + '/tables': (listing, [])},
        version, [account, database, container],
        {'azurerm_cosmosdb_sql_database': [database_id], 'azurerm_cosmosdb_sql_container': [container_id]})
    inventory = fixture['route']

    def route(method, host, path, query, headers, body):
        if (method, host) == ('GET', ARM) and path.endswith('/throughputSettings/default'):
            return 404, {'error': {'code': 'NotFound', 'message': 'No throughput'}}
        return inventory(method, host, path, query, headers, body)

    fixture['route'] = route
    fixture['strict_exempt'] = {'not-found': 'the filter leaves the account out with an ID that does not exist'}
    return fixture
