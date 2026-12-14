# SPDX-License-Identifier: Apache-2.0
"""Azure Resource Manager discovery and refresh against one local subscription."""
from azuread_case import ENV, GRAPH_SCOPE, GRAPH_TOKEN, LOGIN, TENANT, access_token, exchange


def case(key):
    arm = 'management.azure.com'
    subscription = '55555555-5555-4555-8555-555555555555'
    base = '/subscriptions/' + subscription
    discovery = base + '/resourcegroups'
    name = 'fixture-resources'
    identity = base + '/resourceGroups/' + name
    group = {'id': identity, 'name': name, 'type': 'Microsoft.Resources/resourceGroups',
             'location': 'eastus', 'tags': {'environment': 'qualification'},
             'properties': {'provisioningState': 'Succeeded'}}

    # azcore's discovery audience includes a trailing slash. The provider uses
    # the ARM endpoint instead, after inspecting the caller's Graph token.
    discovery_token = access_token('https://management.core.windows.net/')
    arm_token = access_token(f'https://{arm}')
    tokens = {GRAPH_SCOPE: GRAPH_TOKEN, 'https://management.core.windows.net//.default': discovery_token,
              f'https://{arm}/.default': arm_token}
    authority = f'https://{LOGIN}/{TENANT}'
    openid = f'/{TENANT}/v2.0/.well-known/openid-configuration'

    def route(method, host, path, query, headers, body):
        if host == LOGIN:
            if method == 'GET' and path == '/common/discovery/instance':
                return 200, {'tenant_discovery_endpoint': f'https://{LOGIN}{openid}', 'api-version': '1.1',
                             'metadata': [{'preferred_network': LOGIN, 'preferred_cache': LOGIN, 'aliases': [LOGIN]}]}
            if method == 'GET' and path == openid:
                return 200, {'issuer': authority + '/v2.0', 'token_endpoint': authority + '/oauth2/v2.0/token',
                             'authorization_endpoint': authority + '/oauth2/v2.0/authorize',
                             'jwks_uri': authority + '/discovery/v2.0/keys'}
            return exchange(method, path, body, tokens)
        if host != arm or method != 'GET':
            return None
        version = query.get('api-version')
        if path == '/metadata/endpoints' and version == ['2018-01-01']:
            return 200, {'cloudEndpoint': {'AzureCloud': {'endpoint': arm, 'locations': ['eastus']}}}
        auth = headers.get('Authorization')
        if path == discovery and version == ['2025-04-01'] and auth == 'Bearer ' + discovery_token:
            return 200, {'value': [group]}
        if auth != 'Bearer ' + arm_token:
            return None
        if path == base + '/providers' and version == ['2022-09-01']:
            return 200, {'value': [{'namespace': 'Microsoft.Resources', 'registrationState': 'Registered'}]}
        if path == identity and version == ['2023-07-01']:
            return 200, group
        return None

    return {
        'args': ['azure', '--resources=resource_group'],
        'env': {**ENV, 'ARM_SUBSCRIPTION_ID': subscription, 'ARM_RESOURCE_PROVIDER_REGISTRATIONS': 'none'},
        'hosts': [LOGIN, arm],
        'sensitive': [ENV['ARM_CLIENT_SECRET'], *tokens.values()],
        'expected': {'azurerm_resource_group': [identity]},
        'discovery': [discovery],
        'reads': [identity],
        'route': route,
    }
