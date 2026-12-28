# SPDX-License-Identifier: Apache-2.0
"""Linked services whose login is in Key Vault or a managed identity, next to some that hide a password."""
from azurerm_case import BASE, GROUP_ID, GROUP_LIST, arm_case, managed


def case(key):
    version = '2018-06-01'
    factories = '/providers/Microsoft.DataFactory/factories'
    factory_id = GROUP_ID + factories + '/fixture-factory'
    factory = {'id': factory_id, 'name': 'fixture-factory', 'type': 'Microsoft.DataFactory/factories',
               'location': 'eastus', 'properties': {}}

    def service(name, kind, **properties):
        return {'id': f'{factory_id}/linkedservices/{name}', 'name': name, 'type': 'Microsoft.DataFactory/factories/linkedservices',
                'properties': {'type': kind, 'annotations': [], 'typeProperties': properties}}

    def secret(name):
        return {'type': 'AzureKeyVaultSecret', 'secretName': name, 'store': {'referenceName': 'vault', 'type': 'LinkedServiceReference'}}

    database = 'Integrated Security={};Data Source=db.example.test;Initial Catalog=main'
    imported = [
        service('sql-vault', 'SqlServer', connectionString=secret('connection')),
        service('sql-windows', 'SqlServer', connectionString=database.format('True')),
        service('sql-password-vault', 'SqlServer', connectionString=database.format('False') + ';User ID=app', password=secret('password')),
        service('blob-identity', 'AzureBlobStorage', serviceEndpoint='https://fixture.blob.core.windows.net', accountKind='StorageV2'),
    ]
    # Data Factory removes the password or the account key from its answer.
    refused = [
        service('sql-password', 'SqlServer', connectionString=database.format('False') + ';User ID=app'),
        service('blob-key', 'AzureBlobStorage', connectionString='DefaultEndpointsProtocol=https;AccountName=fixture;'),
    ]
    children = {'integrationRuntimes': [], 'linkedservices': [*imported, *refused], 'pipelines': [], 'triggers': [], 'datasets': [],
                'dataflows': []}
    kinds = {'SqlServer': 'azurerm_data_factory_linked_service_sql_server',
             'AzureBlobStorage': 'azurerm_data_factory_linked_service_azure_blob_storage'}
    fixture = arm_case(
        ['--resources=data_factory', '--filter=Type=data_factory;Name=id;Value=unselected'],
        {BASE + factories: (version, [managed(factory)], [factory]), **GROUP_LIST,
         **{f'{factory_id}/{kind}': (version, items) for kind, items in children.items()}},
        version, [*imported, *refused],
        {kind: sorted(item['id'] for item in imported if item['properties']['type'] == api) for api, kind in kinds.items()})
    # No plan contains the refused ones, but the import reads them.
    return {**fixture, 'reads': [item['id'] for item in imported],
            'strict_exempt': {'not-found': 'the filter leaves the factory out with an ID that does not exist'}}
