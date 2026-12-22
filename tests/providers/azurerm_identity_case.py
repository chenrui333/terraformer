# SPDX-License-Identifier: Apache-2.0
"""Exact user-assigned identity and AKS service-account federation, not a token."""
from azurerm_case import GROUP, GROUP_ID, TENANT, arm_case


ISSUER = f'https://eastus.oic.prod-aks.azure.com/{TENANT}/77777777-7777-4777-8777-777777777777/'


def case(key):
    identity_id = GROUP_ID + '/providers/Microsoft.ManagedIdentity/userAssignedIdentities/orders'
    federation_id = identity_id + '/federatedIdentityCredentials/orders-worker'
    identity = {'id': identity_id, 'name': 'orders', 'type': 'Microsoft.ManagedIdentity/userAssignedIdentities',
                'location': 'eastus', 'properties': {'tenantId': TENANT,
                    'clientId': '66666666-6666-4666-8666-666666666666',
                    'principalId': '88888888-8888-4888-8888-888888888888', 'isolationScope': 'None'}}
    federation = {'id': federation_id, 'name': 'orders-worker',
                  'type': identity['type'] + '/federatedIdentityCredentials',
                  'properties': {'issuer': ISSUER, 'audiences': ['api://AzureADTokenExchange'],
                                 'subject': 'system:serviceaccount:orders:worker'}}
    result = arm_case(
        ['--resources=managed_identity', '--resource-group=' + GROUP,
         '--filter=azurerm_federated_identity_credential=' + federation_id,
         '--filter=user_assigned_identity=' + identity_id.replace('/resourceGroups/', '/resourcegroups/')], {}, '2024-11-30', [identity, federation],
        {'azurerm_user_assigned_identity': [identity_id], 'azurerm_federated_identity_credential': [federation_id]},
        lookups={identity_id: identity, federation_id: federation},
    )

    def verify(kind, attrs):
        if kind == 'azurerm_user_assigned_identity':
            if attrs['tenant_id'] != TENANT or attrs['principal_id'] != identity['properties']['principalId']:
                raise RuntimeError('identity tenant or principal changed')
        elif (attrs['user_assigned_identity_id'] != identity_id or attrs['issuer'] != ISSUER or
              attrs['subject'] != federation['properties']['subject'] or attrs['audience'] != federation['properties']['audiences']):
            raise RuntimeError('workload federation no longer targets the selected identity and subject')
        return attrs['id']

    result['identity'] = verify
    return result
