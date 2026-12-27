# SPDX-License-Identifier: Apache-2.0
"""An API key, whose read returns the key itself."""
from datadog_case import datadog_case


def case(key):
    ident, value = '1e721350-be8a-11e9-a77a-0705486660d1', 'synthetic-datadog-key-value'
    base = '/api/v2/api_keys'
    partial = {'id': ident, 'type': 'api_keys', 'attributes': {
        'name': 'Qualification', 'last4': 'alue', 'created_at': '2025-01-01T00:00:00Z', 'modified_at': '2025-01-01T00:00:00Z',
        'remote_config_read_enabled': False}}
    full = {**partial, 'attributes': {**partial['attributes'], 'key': value}}

    def get(path, query):
        if path == base:
            return {'data': [partial], 'meta': {'page': {'total_filtered_count': 1}}}
        return {'data': full} if path == f'{base}/{ident}' else None

    fixture = datadog_case(key, 'api_key', [ident], [base], [f'{base}/{ident}'], get)
    fixture['sensitive'].append(value)
    return fixture
