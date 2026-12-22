# SPDX-License-Identifier: Apache-2.0
"""Objectives, downtimes, log indexes and log metrics, without finished downtimes."""
from datadog_case import datadog_case
from strict import strict


def case(key):
    ids = {name: f'30000000-0000-4000-8000-{number:012d}' for number, name in enumerate(
        ('recurring', 'once', 'ended', 'canceled'), 1)}
    window = {'timeframe': '30d', 'target': 99.9, 'target_display': '99.9'}
    metric = {
        'id': 'a' * 32, 'name': 'Checkout availability', 'type': 'metric', 'description': 'Successful requests',
        'tags': ['env:fixture', 'team:platform'], 'timeframe': '30d', 'target_threshold': 99.9,
        'thresholds': [window],
        'query': {'numerator': 'sum:requests.ok{env:fixture}.as_count()',
                  'denominator': 'sum:requests.all{env:fixture}.as_count()'},
    }
    monitored = {
        'id': 'b' * 32, 'name': 'Checkout alerts', 'type': 'monitor', 'description': '', 'tags': [],
        'timeframe': '7d', 'target_threshold': 99, 'warning_threshold': 99.5, 'monitor_ids': [90123],
        'thresholds': [{'timeframe': '7d', 'target': 99, 'target_display': '99.', 'warning': 99.5, 'warning_display': '99.5'}],
    }
    monitor = {'id': 90123, 'name': 'Checkout', 'type': 'metric alert', 'message': '', 'options': {},
               'query': 'avg(last_5m):avg:checkout.errors{*} > 1'}

    def downtime(name, status, schedule, identifier, message):
        return {'id': ids[name], 'type': 'downtime', 'attributes': {
            'status': status, 'scope': 'env:fixture', 'message': message, 'display_timezone': 'UTC',
            'mute_first_recovery_notification': False, 'monitor_identifier': identifier, 'schedule': schedule,
            'notify_end_states': ['alert', 'warn'], 'notify_end_types': ['expired'],
            'created': '2026-01-02T03:04:05Z', 'modified': '2026-01-02T03:04:05Z'}}

    once = {'start': '2027-01-10T00:00:00Z', 'end': '2027-01-10T02:00:00Z'}
    past = {'start': '2026-01-10T00:00:00Z', 'end': '2026-01-10T02:00:00Z'}
    downtimes = [
        downtime('ended', 'ended', past, {'monitor_tags': ['*']}, None),
        downtime('canceled', 'canceled', past, {'monitor_tags': ['*']}, None),
        downtime('recurring', 'active', {
            'timezone': 'America/New_York',
            'recurrences': [{'duration': '2h', 'rrule': 'FREQ=WEEKLY;INTERVAL=1;BYDAY=SU', 'start': '2026-01-04T01:00:00'}],
        }, {'monitor_tags': ['service:checkout']}, 'Weekly maintenance'),
        downtime('once', 'scheduled', once, {'monitor_id': 90123}, 'Migration'),
    ]
    # Neither limit is set on the first index. The provider reads both as zero.
    indexes = [
        {'name': 'main', 'filter': {'query': ''}, 'num_retention_days': 15, 'exclusion_filters': []},
        {'name': 'audit', 'filter': {'query': 'source:audit'}, 'num_retention_days': 30, 'daily_limit': 5000000,
         'daily_limit_reset': {'reset_time': '14:00', 'reset_utc_offset': '+00:00'},
         'daily_limit_warning_threshold_percentage': 80, 'tags': ['team:security'],
         'exclusion_filters': [{'name': 'health checks', 'is_enabled': True,
                                'filter': {'query': 'path:/health', 'sample_rate': 1.0}}]},
    ]
    metrics = [
        {'id': 'checkout.duration', 'type': 'logs_metrics', 'attributes': {
            'compute': {'aggregation_type': 'distribution', 'path': '@duration', 'include_percentiles': True},
            'filter': {'query': 'service:checkout'}, 'group_by': [{'path': '@http.status_code', 'tag_name': 'status'}]}},
        {'id': 'checkout.errors', 'type': 'logs_metrics', 'attributes': {
            'compute': {'aggregation_type': 'count'}, 'filter': {'query': 'service:checkout status:error'}, 'group_by': []}},
    ]
    slo, schedule = '/api/v1/slo', '/api/v2/downtime'
    index, logs_metric = '/api/v1/logs/config/indexes', '/api/v2/logs/config/metrics'
    details = {
        **{f"{slo}/{item['id']}": {'data': item} for item in (metric, monitored)},
        **{f"{schedule}/{item['id']}": {'data': item} for item in downtimes[2:]},
        **{f"{index}/{item['name']}": item for item in indexes},
        **{f"{logs_metric}/{item['id']}": {'data': item} for item in metrics},
    }
    # The provider checks the monitor behind an objective while planning.
    planned = f"/api/v1/monitor/{monitor['id']}"

    def get(path, query):
        if path == slo and query == {'limit': ['1000']}:
            return {'data': [metric, monitored]}
        if path == schedule and query == {'page[offset]': ['0'], 'page[limit]': ['100']}:
            return {'data': downtimes, 'meta': {'page': {'total_filtered_count': len(downtimes)}}}
        if path == index and not query:
            return {'indexes': indexes}
        if path == logs_metric and not query:
            return {'data': metrics}
        if path == planned:
            return monitor
        if path in details and not query:
            return details[path]
        return None

    def identity(kind, attrs):
        checks = {
            'datadog_service_level_objective': lambda: (
                attrs['query'][0]['numerator'] == metric['query']['numerator'] if attrs['type'] == 'metric'
                else attrs['monitor_ids'] == [90123] and attrs['thresholds'][0]['warning'] == 99.5),
            'datadog_downtime_schedule': lambda: (
                attrs['recurring_schedule']['recurrence'][0]['duration'] == '2h' if attrs['id'] == ids['recurring']
                else attrs['one_time_schedule'] == once and attrs['monitor_identifier']['monitor_id'] == 90123),
            'datadog_logs_index': lambda: (attrs['retention_days'], attrs['disable_daily_limit']) == (
                (15, True) if attrs['name'] == 'main' else (30, False)),
            'datadog_logs_metric': lambda: attrs['compute'][0]['aggregation_type'] == (
                'distribution' if attrs['name'] == 'checkout.duration' else 'count'),
        }
        if not checks[kind]():
            raise RuntimeError(f'incorrect {kind} after refresh: {attrs}')
        return attrs['id']

    discovery = [slo, schedule, index, logs_metric]
    config = datadog_case(key, 'service_level_objective', [], discovery, list(details), get)
    config.update(
        args=[key, '--resources=service_level_objective,downtime_schedule,logs_index,logs_metric'], identity=identity,
        expected={
            'datadog_service_level_objective': [metric['id'], monitored['id']],
            'datadog_downtime_schedule': [ids['recurring'], ids['once']],
            'datadog_logs_index': ['audit', 'main'],
            'datadog_logs_metric': ['checkout.duration', 'checkout.errors'],
        })
    return strict(config, individually=discovery)
