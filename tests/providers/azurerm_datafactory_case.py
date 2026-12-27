# SPDX-License-Identifier: Apache-2.0
"""A pipeline without a concurrency limit, and a trigger for every Monday of a month."""
from azurerm_case import BASE, GROUP_ID, GROUP_LIST, arm_case, managed


def case(key):
    version = '2018-06-01'
    factories = '/providers/Microsoft.DataFactory/factories'
    factory_id = GROUP_ID + factories + '/fixture-factory'
    factory = {'id': factory_id, 'name': 'fixture-factory', 'type': 'Microsoft.DataFactory/factories',
               'location': 'eastus', 'properties': {}}

    def child(kind, name, **properties):
        return {'id': f'{factory_id}/{kind}/{name}', 'name': name, 'type': 'Microsoft.DataFactory/factories/' + kind,
                'properties': properties}

    pipeline = child('pipelines', 'nightly', activities=[
        {'name': 'pause', 'type': 'Wait', 'dependsOn': [], 'userProperties': [], 'typeProperties': {'waitTimeInSeconds': 30}}])
    trigger = child('triggers', 'mondays', type='ScheduleTrigger', runtimeState='Started', annotations=[], pipelines=[
        {'pipelineReference': {'referenceName': 'nightly', 'type': 'PipelineReference'}, 'parameters': {}}],
        typeProperties={'recurrence': {'frequency': 'Month', 'interval': 1, 'startTime': '2025-01-01T00:00:00Z', 'timeZone': 'UTC',
                                       'schedule': {'monthlyOccurrences': [{'day': 'Monday'}]}}})
    children = {'integrationRuntimes': [], 'linkedservices': [], 'pipelines': [pipeline], 'triggers': [trigger], 'datasets': [],
                'dataflows': []}
    fixture = arm_case(['--resources=data_factory', '--filter=Type=data_factory;Name=id;Value=unselected'],
                       {BASE + factories: (version, [managed(factory)], [factory]), **GROUP_LIST,
                        **{f'{factory_id}/{kind}': (version, items) for kind, items in children.items()}},
                       version, [pipeline, trigger],
                       {'azurerm_data_factory_pipeline': [pipeline['id']], 'azurerm_data_factory_trigger_schedule': [trigger['id']]})
    fixture['strict_exempt'] = {'not-found': 'the filter leaves the factory out with an ID that does not exist'}
    return fixture
