# SPDX-License-Identifier: Apache-2.0
"""Azure Resource Manager discovery and refresh against one local subscription."""
from azuread_case import ENV, GRAPH_SCOPE, GRAPH_TOKEN, LOGIN, TENANT, access_token, exchange


ARM = 'management.azure.com'
SUBSCRIPTION = '55555555-5555-4555-8555-555555555555'
BASE = '/subscriptions/' + SUBSCRIPTION
GROUP = 'fixture-resources'
GROUP_ID = BASE + '/resourceGroups/' + GROUP
# The second group belongs to an AKS cluster. Any text in managedBy is not an owner.
GROUPS = [{'id': GROUP_ID, 'name': GROUP, 'type': 'Microsoft.Resources/resourceGroups', 'location': 'eastus',
           'managedBy': 'platform-team'},
          {'id': BASE + '/resourceGroups/MC_apps_prod_eastus', 'name': 'MC_apps_prod_eastus', 'location': 'eastus',
           'type': 'Microsoft.Resources/resourceGroups',
           'managedBy': GROUP_ID + '/providers/Microsoft.ContainerService/managedClusters/prod'}]
GROUP_LIST = {BASE + '/resourcegroups': ('2025-04-01', GROUPS)}


def managed(resource):
    """The listed object again, in the resource group that the cluster owns."""
    return {**resource, 'id': GROUPS[1]['id'] + resource['id'].removeprefix(GROUP_ID)}


def arm_case(args, discovery, read_version, reads, expected, *, lookups=None, actions=None):
    """Each discovery entry supplies the Azure SDK version and one or more list pages.

    read_version is one API version, or a mapping from the last segment of the
    resource type. Actions are read-only POSTs with their version and result.
    """
    by_id = {resource['id']: resource for resource in reads}
    lookups = lookups or {}
    actions = actions or {}

    def current(resource):
        return read_version if isinstance(read_version, str) else read_version[resource['type'].rsplit('/', 1)[1]]
    namespaces = sorted({'Microsoft.Resources', *(r['type'].split('/')[0] for r in reads)})
    pages = {}
    for path, (version, *batches) in discovery.items():
        for index, batch in enumerate(batches):
            page = {'value': batch}
            if index + 1 < len(batches):
                page['nextLink'] = f'https://{ARM}{path}?api-version={version}&$skiptoken={index + 1}'
            pages[path, str(index)] = page

    # azcore's discovery audience includes a trailing slash. The provider uses
    # the ARM endpoint instead, after inspecting the caller's Graph token.
    discovery_token = access_token('https://management.core.windows.net/')
    arm_token = access_token(f'https://{ARM}')
    tokens = {GRAPH_SCOPE: GRAPH_TOKEN, 'https://management.core.windows.net//.default': discovery_token,
              f'https://{ARM}/.default': arm_token}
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
        version = query.get('api-version')
        if (host, method) == (ARM, 'POST') and path in actions and headers.get('Authorization') == 'Bearer ' + arm_token:
            return (200, actions[path][1]) if version == [actions[path][0]] else None
        if host != ARM or method != 'GET':
            return None
        if path == '/metadata/endpoints' and version == ['2018-01-01']:
            return 200, {'cloudEndpoint': {'AzureCloud': {'endpoint': ARM, 'locations': ['eastus']}}}
        auth = headers.get('Authorization')
        if path in discovery and version == [discovery[path][0]] and auth == 'Bearer ' + discovery_token:
            page = pages.get((path, query.get('$skiptoken', ['0'])[0]))
            if page is not None:
                return 200, page
        if path in lookups and auth == 'Bearer ' + discovery_token and version == [read_version]:
            return 200, lookups[path]
        if auth != 'Bearer ' + arm_token:
            return None
        if path == BASE + '/providers' and version == ['2022-09-01']:
            return 200, {'value': [{'namespace': ns, 'registrationState': 'Registered'} for ns in namespaces]}
        if path in by_id and version == [current(by_id[path])]:
            return 200, by_id[path]
        return None

    return {
        'args': ['azure', *args],
        'env': {**ENV, 'ARM_SUBSCRIPTION_ID': SUBSCRIPTION, 'ARM_RESOURCE_PROVIDER_REGISTRATIONS': 'none'},
        'hosts': [LOGIN, ARM],
        'sensitive': [ENV['ARM_CLIENT_SECRET'], *tokens.values()],
        'expected': expected,
        'discovery': [*discovery, *lookups],
        'reads': [*by_id, *actions],
        'route': route,
    }


def case(key):
    group = {'id': GROUP_ID, 'name': GROUP, 'type': 'Microsoft.Resources/resourceGroups',
             'location': 'eastus', 'tags': {'environment': 'qualification'}, 'managedBy': 'platform-team',
             'properties': {'provisioningState': 'Succeeded'}}
    return arm_case(
        ['--resources=resource_group'],
        {BASE + '/resourcegroups': ('2025-04-01', [GROUPS[1]], [group])},
        '2023-07-01', [group],
        {'azurerm_resource_group': [GROUP_ID]},
    )
