# SPDX-License-Identifier: Apache-2.0
"""API tests without optional numbers. Tests with a stored password or token are skipped."""
from datadog_case import datadog_case


def case(key):
    base = '/api/v1/synthetics/tests'
    secret = 'fixture-synthetics-password'

    def test(public_id, name, password, authorization='Bearer {{ TOKEN }}'):
        return {'public_id': public_id, 'name': name, 'status': 'paused', 'type': 'api', 'subtype': 'http',
                'tags': ['team:web'], 'message': 'Page the web team', 'monitor_id': 12345678,
                'locations': ['aws:eu-central-1'],
                'config': {'assertions': [{'type': 'statusCode', 'operator': 'is', 'target': 200}], 'configVariables': [],
                           'request': {'method': 'GET', 'url': f'https://{name}.example.org', 'timeout': 30,
                                       'headers': {'Content-Type': 'application/json', 'Authorization': authorization},
                                       'basicAuth': {'type': 'web', 'username': 'probe', 'password': password}}},
                'options': {'httpVersion': 'any', 'tick_every': 60, 'min_failure_duration': 0, 'min_location_failed': 1}}

    variable = test('abc-def-ghi', 'shop', '{{ PASSWORD }}')
    private = [test('jkl-mno-pqr', 'admin', secret), test('stu-vwx-yza', 'orders', '{{ PASSWORD }}', 'Bearer ' + secret)]
    details = {f'{base}/{prefix}{t["public_id"]}': t for t in (variable, *private) for prefix in ('', 'api/')}

    def get(path, query):
        return {'tests': [variable, *private]} if path == base else details.get(path)

    ident = variable['public_id']
    fixture = datadog_case(key, 'synthetics_test', [ident], [base], [f'{base}/{ident}', f'{base}/api/{ident}'], get)
    fixture['sensitive'].append(secret)
    return fixture
