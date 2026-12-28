# SPDX-License-Identifier: Apache-2.0
"""An action with a template literal, next to the hook and rule that it replaces."""
from urllib.parse import parse_qs


def case(key):
    hostname = 'auth0.fixture.test'
    secret = 'synthetic-auth0-qualification-secret'
    token = 'synthetic-auth0-management-token'
    code = 'exports.onExecutePostLogin = async (event, api) => {\n  console.log(`login ${event.user.email}`);\n};\n'
    api = '/api/v2'
    objects = {
        'auth0_action': (f'{api}/actions/actions', 'actions', {
            'id': '11111111-1111-4111-8111-111111111111', 'name': 'Audit login', 'code': code, 'runtime': 'node22', 'status': 'built',
            'supported_triggers': [{'id': 'post-login', 'version': 'v3'}], 'dependencies': [{'name': 'lodash', 'version': '4.17.21'}],
            'secrets': [], 'all_changes_deployed': True, 'created_at': '2025-01-01T00:00:00Z', 'updated_at': '2025-01-01T00:00:00Z',
            'deployed_version': {'id': '22222222-2222-4222-8222-222222222222', 'number': 1, 'deployed': True}}),
        'auth0_hook': (f'{api}/hooks', 'hooks', {
            'id': '0123456789', 'name': 'audit-signup', 'triggerId': 'post-user-registration', 'enabled': True,
            'script': 'module.exports = (user, context, cb) => {\n  console.log(`signup ${user.email}`);\n  cb();\n};\n',
            'dependencies': {'lodash': '4.17.21'}}),
        'auth0_rule': (f'{api}/rules', 'rules', {
            'id': 'rul_0123456789abcdef', 'name': 'audit-login', 'order': 1, 'enabled': True, 'stage': 'login_success',
            'script': 'function (user, context, callback) {\n  console.log(`login ${user.email}`);\n  callback(null, user, context);\n}\n'}),
    }
    lists = {path: (field, item) for path, field, item in objects.values()}
    details = {f"{path}/{item['id']}": item for path, _, item in objects.values()}
    secrets = f"{api}/hooks/0123456789/secrets"

    def route(method, host, path, query, headers, body):
        if host != hostname:
            return None
        if method == 'POST' and path == '/oauth/token':
            if parse_qs(body.decode()).get('grant_type') != ['client_credentials']:
                return None
            return 200, {'access_token': token, 'token_type': 'Bearer', 'expires_in': 3600}
        if method != 'GET' or headers.get('Authorization') != f'Bearer {token}':
            return None
        if path in lists:
            # The v3 offset pager requests an empty page to terminate.
            field, item = lists[path]
            found = [item] if query.get('page', ['0']) == ['0'] else []
            return 200, {field: found, 'start': 1 - len(found), 'limit': 1, 'total': 1, 'page': 1 - len(found), 'per_page': 1}
        if path in details:
            return 200, details[path]
        return (200, {}) if path == secrets else None

    return dict(args=[key, '--resources=' + ','.join(objects)], hosts=[hostname],
                env={'AUTH0_DOMAIN': hostname, 'AUTH0_CLIENT_ID': 'fixture-inventory', 'AUTH0_CLIENT_SECRET': secret},
                sensitive=[secret, token], route=route, discovery=list(lists), reads=[*details, secrets],
                expected={kind: [item['id']] for kind, (_, _, item) in objects.items()})
