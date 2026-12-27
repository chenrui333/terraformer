# SPDX-License-Identifier: Apache-2.0
"""An enterprise application, whose tags the provider also reads as feature blocks."""
from azuread_case import ENV, GRAPH, GRAPH_SCOPE, GRAPH_TOKEN, LOGIN, PRINCIPAL, exchange


def case(key):
    discovery = '/v1.0/servicePrincipals'
    principals = [
        {'id': '55555555-5555-4555-8555-555555555551', 'appId': '66666666-6666-4666-8666-666666666661', 'displayName': 'Payroll',
         'tags': ['WindowsAzureActiveDirectoryIntegratedApp', 'team-finance'], 'notes': 'Uses ${tenant}', 'preferredSingleSignOnMode': 'saml'},
        {'id': '55555555-5555-4555-8555-555555555552', 'appId': '66666666-6666-4666-8666-666666666662', 'displayName': 'Build agent', 'tags': []},
    ]
    details = {f"{discovery}/{item['id']}": {
        'accountEnabled': True, 'appRoleAssignmentRequired': False, 'appRoles': [], 'oauth2PermissionScopes': [], 'replyUrls': [],
        'alternativeNames': [], 'notificationEmailAddresses': [], 'servicePrincipalNames': [item['appId']],
        'servicePrincipalType': 'Application', 'signInAudience': 'AzureADMyOrg', **item} for item in principals}
    owners = {path + '/owners': {'value': [{'@odata.type': '#microsoft.graph.servicePrincipal', 'id': PRINCIPAL}]} for path in details}
    metadata = {path.replace('/v1.0/', '/beta/'): {'id': item['id'], 'samlMetadataUrl': None} for path, item in details.items()}

    def route(method, host, path, query, headers, body):
        if host == LOGIN:
            return exchange(method, path, body, {GRAPH_SCOPE: GRAPH_TOKEN})
        if host != GRAPH or method != 'GET' or headers.get('Authorization') != 'Bearer ' + GRAPH_TOKEN:
            return None
        if path == discovery and query.get('$select') == ['id,displayName']:
            return 200, {'value': [{name: item[name] for name in ('id', 'displayName')} for item in principals]}
        found = {**details, **owners, **metadata}.get(path)
        return found and (200, found)

    def check_hcl(files):
        text = '\n'.join(files.values())
        if 'team-finance' not in text or 'WindowsAzureActiveDirectoryIntegratedApp' not in text or 'feature' in text:
            raise RuntimeError('tags are not the only form of the features')

    return {
        'args': [key, '--resources=service_principal'], 'env': dict(ENV), 'hosts': [LOGIN, GRAPH],
        'sensitive': [ENV['ARM_CLIENT_SECRET'], GRAPH_TOKEN], 'discovery': [discovery], 'reads': [*details, *owners, *metadata],
        'expected': {'azuread_service_principal': ['/servicePrincipals/' + item['id'] for item in principals]},
        'route': route, 'check_hcl': check_hcl,
    }
