# SPDX-License-Identifier: Apache-2.0
"""Channels with a URL and monitors with private request headers are skipped."""


def case(key):
    token = 'fixture-mackerel-key'
    secret = 'fixture-mackerel-url-token'
    api = 'api.mackerelio.com'
    channels = '/api/v0/channels'
    monitors = '/api/v0/monitors'
    mail = {'id': '4GqAL3rT201', 'name': 'On call', 'type': 'email', 'emails': ['ops@example.test'],
            'userIds': [], 'events': ['alert']}
    posts = [{'id': f'4GqAL3rT21{i}', 'name': kind, 'type': kind, 'url': f'https://{kind}.example.test/{secret}',
              'events': ['alert']} for i, kind in enumerate(('slack', 'webhook', 'google-chat'))]

    def monitor(monitor_id, name, headers):
        return {'id': monitor_id, 'type': 'external', 'name': name, 'url': f'https://{name}.example.test',
                'method': 'GET', 'service': 'platform', 'isMute': False, 'maxCheckAttempts': 1,
                'responseTimeCritical': 3000, 'responseTimeWarning': 1000, 'responseTimeDuration': 5, 'headers': headers}

    plain = monitor('4GqAL3rT301', 'site', [{'name': 'Cache-Control', 'value': 'no-cache'}])
    private = monitor('4GqAL3rT302', 'admin', [{'name': 'Authorization', 'value': secret}])
    # Mackerel leaves out the values that these monitors do not use.
    simple = {'id': '4GqAL3rT303', 'type': 'external', 'name': 'status', 'url': 'https://status.example.test', 'method': 'GET',
              'isMute': False, 'maxCheckAttempts': 1, 'headers': []}
    metric = {'id': '4GqAL3rT304', 'type': 'service', 'name': 'orders', 'service': 'platform', 'metric': 'orders.failed',
              'operator': '>', 'warning': 5, 'critical': 10, 'duration': 3, 'maxCheckAttempts': 1, 'isMute': False}
    kept = [plain, simple, metric]
    details = {f"{monitors}/{m['id']}": m for m in (*kept, private)}

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('X-Api-Key') != token:
            return 403, {'error': {'message': 'invalid key'}}
        if path == channels:
            return 200, {'channels': [mail, *posts]}
        if path == monitors:
            return 200, {'monitors': [*kept, private]}
        if path in details:
            return 200, {'monitor': details[path]}
        return None

    return dict(args=[key, '--resources=channel,monitor'], hosts=[api],
                env={'MACKEREL_API_KEY': token}, sensitive=[token, secret],
                expected={'mackerel_channel': [mail['id']], 'mackerel_monitor': [m['id'] for m in kept]},
                route=route, discovery=[channels, monitors], reads=[channels, *(f"{monitors}/{m['id']}" for m in kept)])
