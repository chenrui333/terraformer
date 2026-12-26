# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-logzio-token'
    api = 'api.logz.io'
    endpoint_id = 1729
    endpoint = {'id': endpoint_id, 'endpointType': 'Custom', 'title': 'Platform incidents',
                'description': 'Send platform alerts', 'url': 'https://alerts.example.invalid/events',
                'method': 'POST', 'bodyTemplate': {'source': 'platform'}}
    # The provider requires the key of this endpoint, so an import skips it.
    service_key = 'fixture-logzio-pagerduty-key'
    keyed = {'id': 1730, 'endpointType': 'PagerDuty', 'title': 'On call', 'description': '', 'serviceKey': service_key}
    base = '/v1/endpoints'
    detail = base + '/' + str(endpoint_id)

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('X-API-TOKEN') != token:
            return 403, {'errorMessage': 'invalid token'}
        if path == base:
            return 200, [endpoint, keyed]
        if path == detail:
            return 200, endpoint
        if path == f"{base}/{keyed['id']}":
            return 200, keyed
        return None

    return dict(args=[key, '--resources=alert_notification_endpoints'], hosts=[api],
                env={'LOGZIO_API_TOKEN': token}, sensitive=[token, service_key],
                expected={'logzio_endpoint': [str(endpoint_id)]},
                route=route, discovery=[base], reads=[detail])
