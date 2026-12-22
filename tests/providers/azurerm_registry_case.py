# SPDX-License-Identifier: Apache-2.0
"""Registries without the admin password that AzureRM reads, and webhooks without callback credentials."""
from azurerm_case import BASE, GROUP_ID, GROUP_LIST, arm_case, managed


def case(key):
    listing, version = '2026-11-01', '2025-11-01'
    provider = GROUP_ID + '/providers/Microsoft.ContainerRegistry/registries'

    def registry(name, sku, **properties):
        return {'id': f'{provider}/{name}', 'name': name, 'location': 'eastus', 'type': 'Microsoft.ContainerRegistry/registries',
                'sku': {'name': sku, 'tier': sku}, 'tags': {'environment': 'qualification'}, 'properties': {
                    'loginServer': name + '.azurecr.io', 'provisioningState': 'Succeeded', 'adminUserEnabled': False,
                    'publicNetworkAccess': 'Enabled', 'zoneRedundancy': 'Disabled', 'anonymousPullEnabled': False,
                    'dataEndpointEnabled': False, 'dataEndpointHostNames': [], 'networkRuleBypassOptions': 'AzureServices',
                    'networkRuleBypassAllowedForTasks': False, 'roleAssignmentMode': 'LegacyRegistryPermissions',
                    'encryption': {'status': 'disabled'}, 'policies': {
                        'quarantinePolicy': {'status': 'disabled'}, 'exportPolicy': {'status': 'enabled'},
                        'retentionPolicy': {'days': 7, 'status': 'disabled'},
                        'azureADAuthenticationAsArmPolicy': {'status': 'enabled'}}, **properties}}

    images = registry('fixtureimages', 'Premium', networkRuleSet={
        'defaultAction': 'Deny', 'ipRules': [{'action': 'Allow', 'value': '203.0.113.0/24'}]})
    admin = registry('fixtureadmin', 'Premium', adminUserEnabled=True, networkRuleSet={'defaultAction': 'Allow', 'ipRules': []})

    def webhook(name):
        return {'id': f'{images["id"]}/webHooks/{name}', 'name': name, 'location': 'eastus',
                'type': 'Microsoft.ContainerRegistry/registries/webhooks', 'tags': {}, 'properties': {
                    'status': 'enabled', 'scope': 'orders:*', 'actions': ['push', 'delete'], 'provisioningState': 'Succeeded'}}

    deploy, chat = webhook('deploy'), webhook('chat')
    # The registry service lists "webhooks", but AzureRM parses "webHooks".
    listed = [{**hook, 'id': hook['id'].replace('/webHooks/', '/webhooks/')} for hook in (deploy, chat)]
    secrets = ['fixture-registry-admin-password', 'fixture-webhook-token']
    replicas = [{'id': r['id'] + '/replications', 'type': 'Microsoft.ContainerRegistry/registries/replications', 'value': []} for r in (images, admin)]
    virtual_node = managed({'id': GROUP_ID + '/providers/Microsoft.ContainerInstance/containerGroups/pod', 'name': 'pod'})
    fixture = arm_case(
        ['--resources=container'],
        {BASE + '/providers/Microsoft.ContainerInstance/containerGroups': ('2026-07-01', [virtual_node]), **GROUP_LIST,
         BASE + '/providers/Microsoft.ContainerRegistry/registries': (listing, [images], [managed(images), admin]),
         images['id'] + '/webhooks': (listing, listed[:1], listed[1:]), admin['id'] + '/webhooks': (listing, [])},
        version, [images, admin, *replicas, deploy, chat],
        {'azurerm_container_registry': [f'{admin["id"]}|Premium|True|None', f'{images["id"]}|Premium|False|None'],
         'azurerm_container_registry_webhook': [f'{deploy["id"]}|fixtureimages|https://deploy.example.org/registry']},
        actions={admin['id'] + '/listCredentials': (version, {'username': 'fixtureadmin', 'passwords': [
                     {'name': 'password', 'value': secrets[0]}, {'name': 'password2', 'value': secrets[0]}]}),
                 deploy['id'] + '/getCallbackConfig': (version, {'serviceUri': 'https://deploy.example.org/registry'}),
                 chat['id'] + '/getCallbackConfig': (version, {'serviceUri': 'https://chat.example.org/hook',
                                                               'customHeaders': {'Authorization': secrets[1]}})})
    fixture['sensitive'] += secrets
    # Neither plan reads the webhook that the import left out.
    fixture['reads'] = [path for path in fixture['reads'] if not path.startswith(chat['id'])]

    def identity(kind, attrs):
        if kind == 'azurerm_container_registry':
            return f'{attrs["id"]}|{attrs["sku"]}|{attrs["admin_enabled"]}|{attrs["admin_password"] or None}'
        return f'{attrs["id"]}|{attrs["registry_name"]}|{attrs["service_uri"]}'

    fixture['identity'] = identity
    return fixture
