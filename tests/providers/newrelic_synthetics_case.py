# SPDX-License-Identifier: Apache-2.0
"""Simple and scripted monitors. The provider has one resource for each group.

It does not read private locations. A script with a password stays out."""
from base64 import b64encode
import json


def case(key):
    token = 'fixture-newrelic-key'
    api, synthetics = 'api.newrelic.com', 'synthetics.newrelic.com'
    account_id = 1234567
    listing, graph = '/synthetics/api/v4/monitors', '/graphql'
    script = 'const user = "fixture";\n$http.get(`https://shop.example.test/${user}`, () => {});\n'
    runtime = {'runtimeType': 'CHROME_BROWSER', 'runtimeTypeVersion': '100', 'scriptLanguage': 'JAVASCRIPT',
               'deviceOrientation': 'NONE', 'deviceType': 'NONE'}
    node = {'runtimeType': 'NODE_API', 'runtimeTypeVersion': '16.10', 'scriptLanguage': 'JAVASCRIPT'}
    monitors, entities, scripts = [], {}, {}
    expected = {'newrelic_synthetics_monitor': [], 'newrelic_synthetics_script_monitor': []}
    public, password = 'AWS_US_EAST_2', 'fixture-script-password'
    variants = [('SIMPLE', {}, script, [public]), ('BROWSER', runtime, script, [public]), ('SCRIPT_BROWSER', runtime, script, [public]),
                ('SCRIPT_API', node, script, [public]), ('SCRIPT_API', node, f'$http.get("https://probe:{password}@shop.example.test/");', [public]),
                ('SCRIPT_API', node, script, [public, '1234-office-A1B'])]
    for index, (kind, tags, text, locations) in enumerate(variants):
        uuid = f'{index}0000000-0000-4000-8000-000000000000'
        guid = b64encode(f'{account_id}|SYNTH|MONITOR|{uuid}'.encode()).decode().rstrip('=')
        name = f'Shop {kind.lower()} {index}'
        monitors.append({'id': uuid, 'name': name, 'type': kind, 'status': 'ENABLED', 'frequency': 5, 'locations': locations})
        entities[guid] = {
            '__typename': 'SyntheticMonitorEntity', 'accountId': account_id, 'guid': guid, 'name': name, 'monitorId': uuid,
            'monitorType': kind, 'period': 5, 'monitorSummary': {'status': 'ENABLED'}, 'type': 'MONITOR', 'domain': 'SYNTH',
            'tags': [{'key': k, 'values': [v]} for k, v in {'publicLocation': 'Columbus, OH, USA', **tags}.items()]}
        if kind in ('SIMPLE', 'BROWSER'):
            entities[guid]['monitoredUrl'] = 'https://shop.example.test'
        scripts[guid] = text
        if index < 4:
            expected['newrelic_synthetics_script_monitor' if 'SCRIPT' in kind else 'newrelic_synthetics_monitor'].append(guid)

    def route(method, host, path, query, headers, body):
        if token not in (headers.get('Api-Key'), headers.get('X-Api-Key')):
            return None
        if (method, host, path) == ('GET', synthetics, listing):
            return 200, {'monitors': monitors, 'count': len(monitors)}
        if (method, host, path) != ('POST', api, graph):
            return None
        variables = json.loads(body).get('variables', {})
        if list(variables) == ['guid'] and variables['guid'] in entities:
            return 200, {'data': {'actor': {'entity': entities[variables['guid']]}}}
        if variables.get('accountID') == account_id and variables.get('monitorGuid') in scripts:
            return 200, {'data': {'actor': {'account': {'synthetics': {'script': {'text': scripts[variables['monitorGuid']]}}}}}}
        return None

    return dict(args=[key, '--resources=synthetics'], hosts=[api, synthetics],
                env={'NEW_RELIC_API_KEY': token, 'NEW_RELIC_ACCOUNT_ID': str(account_id)}, sensitive=[token, password],
                expected={kind: sorted(ids) for kind, ids in expected.items()}, route=route, discovery=[listing], reads=[graph],
                outcome={('credential', 'newrelic_synthetics_script_monitor'): 1, ('unsupported', 'newrelic_synthetics_script_monitor'): 1})
