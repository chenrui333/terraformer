# SPDX-License-Identifier: Apache-2.0
"""Monitor governance, scheduled maintenance and incident notification routing."""
from datadog_case import datadog_case


def case(key):
    config = '/api/v2/monitor/policy'
    notification = '/api/v2/monitor/notification_rule'
    correction = '/api/v1/slo/correction'
    template = '/api/v2/incidents/config/notification-templates'
    rule = '/api/v2/incidents/config/notification-rules'
    incident = {'data': {'id': '50000000-0000-4000-8000-000000000010', 'type': 'incident_types'}}
    timestamps = {'created': '2025-01-02T03:04:05Z', 'modified': '2025-02-02T03:04:05Z'}
    records = {
        config: {'id': '50000000-0000-4000-8000-000000000001', 'type': 'monitor-config-policy',
                 'attributes': {'policy_type': 'tag', 'policy': {
                     'tag_key': 'env', 'valid_tag_values': ['staging', 'production'], 'tag_key_required': False}}},
        notification: {'id': '50000000-0000-4000-8000-000000000002', 'type': 'monitor-notification-rule',
                       'attributes': {'name': 'Checkout alerts', 'recipients': ['slack-checkout'],
                                      'filter': {'scope': 'env:production AND service:checkout'}}},
        correction: {'id': '50000000-0000-4000-8000-000000000003', 'type': 'correction',
                     'attributes': {'slo_id': 'a' * 32, 'start': 1800000000, 'end': 1800003600,
                                    'description': 'Database migration', 'category': 'Scheduled Maintenance',
                                    'timezone': 'UTC', 'rrule': None, 'duration': None}},
        template: {'id': '50000000-0000-4000-8000-000000000004', 'type': 'notification_templates',
                   'attributes': {**timestamps, 'name': 'Incident opened', 'category': 'incident',
                                  'subject': 'Incident {{incident.id}}', 'content': 'Review {{incident.title}}'},
                   'relationships': {'incident_type': incident}},
        rule: {'id': '50000000-0000-4000-8000-000000000005', 'type': 'incident_notification_rules',
               'attributes': {**timestamps, 'conditions': [{'field': 'state', 'values': ['active']}],
                              'enabled': True, 'handles': ['@team@example.test'],
                              'trigger': 'incident_created_trigger', 'visibility': 'organization'},
               'relationships': {'incident_type': incident}},
    }
    records[rule]['relationships']['notification_template'] = {'data': {
        'id': records[template]['id'], 'type': records[template]['type']}}
    collections = {path: [item] for path, item in records.items()}
    collections[correction].append({
        'id': '50000000-0000-4000-8000-000000000006', 'type': 'correction',
        'attributes': {**records[correction]['attributes'], 'end': None, 'duration': 3600,
                       'rrule': 'RRULE:FREQ=DAILY;INTERVAL=10;COUNT=5', 'description': 'Regular maintenance'},
    })
    details = {f"{path}/{item['id']}": item for path, items in collections.items() for item in items}
    pages = {notification: {'page': ['0'], 'per_page': ['1000']}, correction: {'limit': ['100'], 'offset': ['0']}}

    def get(path, query):
        if path in collections and query == pages.get(path, {}):
            return {'data': collections[path]}
        if path in details and not query:
            return {'data': details[path]}
        return None

    services = {'monitor_config_policy': config, 'monitor_notification_rule': notification,
                'slo_correction': correction, 'incident_notification_template': template,
                'incident_notification_rule': rule}
    fixture = datadog_case(key, ','.join(services), [], list(records), list(details), get)
    fixture['expected'] = {f'datadog_{service}': [item['id'] for item in collections[path]]
                           for service, path in services.items()}
    return fixture
