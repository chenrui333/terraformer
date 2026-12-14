# SPDX-License-Identifier: Apache-2.0
"""Discover teams before settings; the provider reads by team and matches the permission UUID."""
from datadog_case import datadog_case


def case(key):
    base = '/api/v2/team'
    team = {'id': '0ec55c73-8659-4d1c-bd31-6a164d510330', 'type': 'team',
            'attributes': {'handle': 'fixture', 'name': 'Fixture'}}
    settings = f"{base}/{team['id']}/permission-settings"
    permissions = [
        {'id': '1bc8a14a-f392-4bc2-9420-80b77b5c8b13', 'type': 'team_permission_settings',
         'attributes': {'action': 'manage_membership', 'value': 'members'}},
        {'id': '28cb4ae0-c881-464e-90b8-b74776858977', 'type': 'team_permission_settings',
         'attributes': {'action': 'edit', 'value': 'admins'}},
    ]

    def get(path, query):
        if path == base and query == {'page[number]': ['0'], 'page[size]': ['100']}:
            return {'data': [team], 'meta': {'pagination': {'total_count': 1}}}
        if path == settings and not query:
            return {'data': permissions}
        return None

    # The human import key is team_id:action; persisted IDs are the API IDs.
    return datadog_case(key, 'team_permission_setting', [p['id'] for p in permissions],
                        [base, settings], [settings], get)
