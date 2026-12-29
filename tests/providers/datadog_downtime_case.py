# SPDX-License-Identifier: Apache-2.0
"""Import downtimes of the first API, one of them with a recurrence. The provider drops canceled ones."""
from datadog_case import datadog_case


def case(key):
    base = '/api/v1/downtime'

    def downtime(number, **values):
        return {'id': number, 'active': False, 'active_child': None, 'canceled': None, 'creator_id': 7, 'disabled': False,
                'downtime_type': 2, 'message': 'Planned work', 'monitor_id': None, 'monitor_tags': ['*'],
                'mute_first_recovery_notification': False, 'parent_id': None, 'recurrence': None, 'scope': ['env:staging'],
                'start': 1893456000, 'end': 1893459600, 'timezone': 'UTC', 'updater_id': None, **values}

    weekly = {'period': 1, 'rrule': None, 'type': 'weeks', 'until_date': None, 'until_occurrences': 3, 'week_days': ['Mon', 'Fri']}
    def child(number, parent, **values):
        fields = downtime(number, parent_id=parent, recurrence=weekly, **values)
        del fields['active_child']
        return fields

    downtimes = [
        downtime(1001, monitor_id=5005, scope=['env:staging', 'service:web']),
        downtime(1002, recurrence=weekly, monitor_tags=['team:core'], message='Weekly work'),
        # The provider reads the active child instead of its parent.
        downtime(1003, canceled=1893450000, recurrence=weekly, message='Parent', active_child=child(2003, 1003, message='Next work')),
        downtime(1004, canceled=1893450000),
        downtime(1005, recurrence=weekly, active_child=child(2005, 1005, canceled=1893450000)),
    ]
    details = {f"{base}/{item['id']}": item for item in downtimes[:3]}

    def get(path, query):
        return downtimes if path == base else details.get(path)

    def check_hcl(files):
        text = '\n'.join(files.values())
        for want in ('"5005"', 'service:web', 'weeks', 'team:core', 'Weekly work', 'Next work'):
            if want not in text:
                raise RuntimeError(f'{want} is missing')

    return {**datadog_case(key, 'downtime', ['1001', '1002', '1003'], [base], list(details), get), 'check_hcl': check_hcl}
