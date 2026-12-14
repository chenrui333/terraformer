# SPDX-License-Identifier: Apache-2.0
"""Synthetic Entra client credentials and Microsoft Graph security group."""
from base64 import urlsafe_b64encode
import json
from urllib.parse import parse_qs


LOGIN = 'login.microsoftonline.com'
GRAPH = 'graph.microsoft.com'
TENANT = '11111111-1111-4111-8111-111111111111'
PRINCIPAL = '33333333-3333-4333-8333-333333333333'
ENV = {
    'ARM_TENANT_ID': TENANT,
    'ARM_CLIENT_ID': '22222222-2222-4222-8222-222222222222',
    'ARM_CLIENT_SECRET': 'fixture-only-entra-client-secret',
    'ARM_USE_CLI': 'false',
}


def access_token(audience):
    # Both HashiCorp providers decode these claims to identify the caller.
    claims = {'aud': audience, 'appid': ENV['ARM_CLIENT_ID'], 'oid': PRINCIPAL,
              'tid': TENANT, 'idtyp': 'app', 'exp': 4102444800}
    payload = urlsafe_b64encode(json.dumps(claims).encode()).decode().rstrip('=')
    return f'eyJhbGciOiJub25lIn0.{payload}.'  # Unsigned, fixture-only JWT.


def exchange(method, path, body, tokens):
    if method != 'POST' or path != f'/{TENANT}/oauth2/v2.0/token':
        return None
    form = parse_qs(body.decode())
    if (form.get('grant_type') != ['client_credentials'] or
            form.get('client_id') != [ENV['ARM_CLIENT_ID']] or
            form.get('client_secret') != [ENV['ARM_CLIENT_SECRET']]):
        return None
    # MSAL appends OpenID scopes to the API scope; go-azure-sdk sends it alone.
    scope = form.get('scope', [''])[0].partition(' ')[0]
    if scope in tokens:
        return 200, {'token_type': 'Bearer', 'expires_in': 3600, 'access_token': tokens[scope]}
    return None


GRAPH_TOKEN = access_token(f'https://{GRAPH}')
GRAPH_SCOPE = f'https://{GRAPH}/.default'


def case(key):
    group = {'id': '44444444-4444-4444-8444-444444444444', 'displayName': 'Fixture Operators'}
    identity = '/groups/' + group['id']
    # Terraformer lists selected fields on v1.0; the provider refreshes via beta.
    discovery = '/v1.0/groups'
    detail = '/beta' + identity
    relations = {
        detail + '/owners': [{'@odata.type': '#microsoft.graph.servicePrincipal', 'id': PRINCIPAL}],
        detail + '/members': [],
        detail + '/memberOf': [],
    }

    def route(method, host, path, query, headers, body):
        if host == LOGIN:
            return exchange(method, path, body, {GRAPH_SCOPE: GRAPH_TOKEN})
        if host != GRAPH or method != 'GET' or headers.get('Authorization') != 'Bearer ' + GRAPH_TOKEN:
            return None
        if path == discovery and query.get('$select') == ['id,displayName']:
            return 200, {'value': [group]}
        if path == detail:
            return 200, {**group, 'description': 'Local qualification security group',
                         'securityEnabled': True, 'mailEnabled': False, 'mailNickname': 'fixtureoperators',
                         'groupTypes': [], 'membershipRule': None, 'isAssignableToRole': False}
        if path in relations:
            return 200, {'value': relations[path]}
        return None

    return {
        'args': [key, '--resources=group'],
        'env': dict(ENV),
        'hosts': [LOGIN, GRAPH],
        'sensitive': [ENV['ARM_CLIENT_SECRET'], GRAPH_TOKEN],
        'expected': {'azuread_group': [identity]},
        'discovery': [discovery],
        'reads': [detail, *relations],
        'route': route,
    }
