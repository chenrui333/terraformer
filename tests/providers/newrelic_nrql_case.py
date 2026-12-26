# SPDX-License-Identifier: Apache-2.0
"""All alert groups, with a NRQL condition that has no value for the deprecated duration."""
import json


def case(key):
    token = 'fixture-newrelic-key'
    api = 'api.newrelic.com'
    account_id = 1234567
    policy_id, condition_id = 17531, 24680
    policies, conditions, nrql = ('/v2/alerts_policies.json', '/v2/alerts_conditions.json', '/v2/alerts_nrql_conditions.json')
    channels = '/v2/alerts_channels.json'
    graph = '/graphql'

    def term(priority, threshold):
        return {'operator': 'ABOVE', 'priority': priority, 'threshold': threshold, 'thresholdDuration': 300,
                'thresholdOccurrences': 'ALL', 'disableHealthStatusReporting': False, 'disableEventCreation': False}

    condition = {
        'id': str(condition_id), 'name': 'Checkout errors', 'policyId': str(policy_id), 'enabled': True, 'type': 'STATIC',
        'description': 'Checkout is failing', 'entityGuid': 'MTIzNDU2N3xBSU9QU3xDT05ESVRJT058MjQ2ODA', 'titleTemplate': None,
        'runbookUrl': 'https://runbooks.example.test/checkout', 'targetEntity': None,
        'nrql': {'query': 'SELECT count(*) FROM TransactionError', 'evaluationOffset': None, 'dataAccountId': account_id},
        'terms': [term('CRITICAL', 10), term('WARNING', 5)], 'violationTimeLimit': None, 'violationTimeLimitSeconds': 86400,
        'expiration': {'closeViolationsOnExpiration': False, 'expirationDuration': None, 'openViolationOnExpiration': False,
                       'ignoreOnExpectedTermination': False},
        'signal': {'aggregationWindow': 60, 'evaluationOffset': None, 'evaluationDelay': None, 'fillOption': 'NONE', 'fillValue': None,
                   'aggregationMethod': 'EVENT_FLOW', 'aggregationDelay': 120, 'aggregationTimer': None, 'slideBy': None}}
    policy = {'id': str(policy_id), 'name': 'Platform alerts', 'accountId': account_id, 'incidentPreference': 'PER_CONDITION',
              'entityGuid': 'MTIzNDU2N3xBSU9QU3xQT0xJQ1l8MTc1MzE'}

    def route(method, host, path, query, headers, body):
        if host != api:
            return None
        if headers.get('Api-Key') != token:
            return 403, {'error': {'title': 'invalid key'}}
        if method == 'GET' and path == policies:
            return 200, {'policies': [{'id': policy_id, 'name': policy['name'], 'incident_preference': 'PER_CONDITION'}]}
        if method == 'GET' and path == channels:
            return 200, {'channels': []}
        if method == 'GET' and query.get('policy_id') == [str(policy_id)]:
            if path == conditions:
                return 200, {'conditions': []}
            if path == nrql:
                return 200, {'nrql_conditions': [{'id': condition_id, 'name': condition['name'], 'type': 'static', 'enabled': True}]}
        if method == 'POST' and path == graph:
            variables = json.loads(body).get('variables')
            if variables == {'accountID': account_id, 'policyID': str(policy_id)}:
                found = {'policy': policy}
            elif variables == {'accountId': account_id, 'id': str(condition_id)}:
                found = {'nrqlCondition': condition}
            else:
                return None
            return 200, {'data': {'actor': {'account': {'alerts': found}}}}
        return None

    return dict(args=[key, '--resources=alert'], hosts=[api],
                env={'NEW_RELIC_API_KEY': token, 'NEW_RELIC_ACCOUNT_ID': str(account_id)}, sensitive=[token],
                expected={'newrelic_alert_policy': [str(policy_id)], 'newrelic_nrql_alert_condition': [f'{policy_id}:{condition_id}']},
                route=route, discovery=[channels, policies, conditions, nrql], reads=[graph])
