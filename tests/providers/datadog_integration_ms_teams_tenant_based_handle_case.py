# SPDX-License-Identifier: Apache-2.0
"""Datadog's Teams provider resolves display names through a second filtered list."""
from datadog_case import datadog_case


def case(key):
    base = '/api/v2/integration/ms-teams/configuration/tenant-based-handles'
    handle_id = '13c73f30-fb80-470b-9a05-1806f0c815ce'
    detail = f'{base}/{handle_id}'
    attrs = {
        'name': 'fixture-alerts',
        'channel_id': '19:fixture@thread.tacv2',
        'team_id': 'de665483-ce89-46de-8e81-7ff9d710115c',
        'tenant_id': '48b478b2-b55e-44eb-884b-f96963240cbc',
    }
    info = {
        'id': handle_id,
        'type': 'ms-teams-tenant-based-handle-info',
        'attributes': {**attrs, 'channel_name': 'Alerts', 'team_name': 'Platform', 'tenant_name': 'Fixture'},
    }

    def get(path, query):
        if path == base and query in ({}, {'name': [attrs['name']]}):
            return {'data': [info]}
        if path == detail and not query:
            return {'data': {'id': handle_id, 'type': 'tenant-based-handle', 'attributes': attrs}}
        return None

    return datadog_case(key, 'integration_ms_teams_tenant_based_handle', [handle_id], [base], [detail, base], get)
