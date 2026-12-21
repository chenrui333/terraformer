# SPDX-License-Identifier: Apache-2.0
"""Metric monitor refresh alongside a Synthetics-owned monitor that must be skipped."""
import json

from datadog_case import datadog_case


def case(key, *, direct=False):
    base = '/api/v1/monitor'
    monitor = {
        'id': 90123,
        'name': 'Fixture CPU usage',
        'type': 'metric alert',
        'query': 'avg(last_5m):avg:system.cpu.user{env:fixture} > 85',
        'message': 'Check fixture CPU usage: {{value}}',
        'tags': ['env:fixture', 'team:platform'],
        # The pinned provider's GET cassette distinguishes null from absence.
        'restricted_roles': None,
        'options': {
            'thresholds': {'critical': 85, 'critical_recovery': 75},
            'include_tags': True,
            'require_full_window': True,
            'new_host_delay': 300,
            'no_data_timeframe': 10,
            'notify_no_data': False,
        },
    }
    synthetic = {'id': 90124, 'type': 'synthetics alert', 'name': 'Fixture probe',
                 'query': 'synthetics(test-id).last(2).count_by_status() >= 1',
                 'message': 'Fixture probe failed', 'options': {'thresholds': {'critical': 1}}}
    detail = f"{base}/{monitor['id']}"

    def get(path, query):
        if path == base and query == {'page': ['0'], 'page_size': ['1000']}:
            # The whole first page is owned by Synthetics. Pagination must
            # count API rows rather than eligible Terraform resources.
            return [dict(synthetic, id=synthetic['id'] + i) for i in range(1000)]
        if path == base and query == {'page': ['1'], 'page_size': ['1000']}:
            return [monitor]
        # Both monitors are readable. A missing detail would let a broken
        # discovery filter pass when the provider drops a 404 from state.
        if query == {'with_assets': ['true']} or (direct and not query):
            if path == detail:
                return monitor
            if path == f"{base}/{synthetic['id']}":
                return synthetic
        return None

    def validate(path, body):
        if path != detail + '/validate':
            return None
        payload = json.loads(body)
        if any(payload.get(field) != monitor[field] for field in ('name', 'type', 'query', 'message')):
            return 400, {'errors': ['unexpected monitor definition']}
        if payload.get('options', {}).get('thresholds') != monitor['options']['thresholds']:
            return 400, {'errors': ['unexpected monitor thresholds']}
        return 200, {}

    return datadog_case(key, 'monitor', [str(monitor['id'])], [base], [detail], get, validate=validate)
