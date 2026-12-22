# SPDX-License-Identifier: Apache-2.0
"""Grants at or below the subscription, without inherited ones or those of an AKS node group."""
from azurerm_case import BASE, GROUP_ID, arm_case
from azurerm_privatedns_case import GROUPS


def case(key):
    provider = '/providers/Microsoft.Authorization/roleAssignments'
    reader = BASE + '/providers/Microsoft.Authorization/roleDefinitions/acdd72a7-3385-48ef-bd42-f606fba81ae7'
    custom = BASE + '/providers/Microsoft.Authorization/roleDefinitions/88888888-8888-4888-8888-888888888888'

    def grant(scope, digit, role, kind='Group', **fields):
        name = '-'.join([digit * 8, digit * 4, '4' + digit * 3, '8' + digit * 3, digit * 12])
        return {'id': f'{scope}{provider}/{name}', 'name': name, 'type': 'Microsoft.Authorization/roleAssignments', 'properties': {
            'scope': scope, 'roleDefinitionId': role, 'principalId': '99999999-9999-4999-8999-999999999999',
            'principalType': kind, 'description': None, 'condition': None, 'conditionVersion': None, **fields}}

    storage = GROUP_ID + '/providers/Microsoft.Storage/storageAccounts/fixturestorage'
    grants = [grant(BASE, '1', reader), grant(GROUP_ID, '2', custom, 'User', description='On-call ${orders}'),
              grant(storage, '3', reader, 'ServicePrincipal', condition="((!(ActionMatches{'x'})))", conditionVersion='2.0')]
    foreign = [grant('/providers/Microsoft.Management/managementGroups/platform', '4', reader),
               grant(GROUPS[1]['id'], '5', reader, 'ServicePrincipal')]
    roles = [{'id': path, 'name': path.rsplit('/', 1)[1], 'type': 'Microsoft.Authorization/roleDefinitions',
              'properties': {'roleName': title, 'type': kind, 'permissions': [], 'assignableScopes': [BASE]}}
             for path, title, kind in ((reader, 'Reader', 'BuiltInRole'), (custom, 'Orders operator', 'CustomRole'))]
    fixture = arm_case(
        ['--resources=role_assignment'],
        {BASE + provider: ('2022-04-01', [foreign[0], grants[0], foreign[1]], grants[1:]), BASE + '/resourcegroups': ('2025-04-01', GROUPS)},
        {'roleAssignments': '2022-04-01', 'roleDefinitions': '2022-05-01-preview'}, [*grants, *roles],
        {'azurerm_role_assignment': sorted(
            '|'.join([g['id'], p['scope'], p['roleDefinitionId'], p['principalType'], p['condition'] or ''])
            for g in grants for p in [g['properties']])})

    def identity(kind, attrs):
        return '|'.join([attrs['id'], attrs['scope'], attrs['role_definition_id'], attrs['principal_type'], attrs['condition'] or ''])

    fixture['identity'] = identity
    return fixture
