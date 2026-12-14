# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-logzio-token'
    api = 'api.logz.io'
    endpoint_id = 1729
    endpoint = {'id': endpoint_id, 'endpointType': 'Custom', 'title': 'Platform incidents',
                'description': 'Send platform alerts', 'url': 'https://alerts.example.invalid/events',
                'method': 'POST', 'bodyTemplate': {'source': 'platform'}}
    base = '/v1/endpoints'
    detail = base + '/' + str(endpoint_id)

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('X-API-TOKEN') != token:
            return 403, {'errorMessage': 'invalid token'}
        if path == base:
            return 200, [endpoint]
        if path == detail:
            return 200, endpoint
        return None

    return dict(args=[key, '--resources=alert_notification_endpoints'], hosts=[api],
                env={'LOGZIO_API_TOKEN': token}, sensitive=[token],
                expected={'logzio_endpoint': [str(endpoint_id)]},
                route=route, discovery=[base], reads=[detail])
