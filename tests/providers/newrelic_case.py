# SPDX-License-Identifier: Apache-2.0
import json


def case(key):
    token = 'fixture-newrelic-key'
    api = 'api.newrelic.com'
    account_id = 1234567
    policy_id = 17531
    name = 'Platform alerts'
    preference = 'PER_CONDITION'
    base = '/v2/alerts_policies.json'
    graph = '/graphql'

    def route(method, host, path, query, headers, body):
        if host != api:
            return None
        if headers.get('Api-Key') != token:
            return 403, {'error': {'title': 'invalid key'}}
        # Discovery uses a numeric REST ID; NerdGraph reads it as a scoped string ID.
        if method == 'GET' and path == base:
            return 200, {'policies': [{'id': policy_id, 'name': name, 'incident_preference': preference}]}
        if method == 'POST' and path == graph:
            request = json.loads(body)
            if request.get('variables') != {'accountID': account_id, 'policyID': str(policy_id)}:
                return None
            operation = ''.join(request['query'].split())
            if not operation.startswith('query(') or 'policy(id:$policyID)' not in operation:
                return None
            policy = {'id': str(policy_id), 'name': name, 'accountId': account_id,
                      'incidentPreference': preference, 'entityGuid': 'MTIzNDU2N3xBSU9QU3xQT0xJQ1l8MTc1MzE'}
            return 200, {'data': {'actor': {'account': {'alerts': {'policy': policy}}}}}
        return None

    return dict(args=[key, '--resources=alert_policy'], hosts=[api],
                env={'NEW_RELIC_API_KEY': token, 'NEW_RELIC_ACCOUNT_ID': str(account_id)},
                sensitive=[token], expected={'newrelic_alert_policy': [str(policy_id)]},
                route=route, discovery=[base], reads=[graph])
