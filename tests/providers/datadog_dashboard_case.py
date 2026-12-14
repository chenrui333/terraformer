# SPDX-License-Identifier: Apache-2.0
"""Dashboard discovery returns summaries; only refresh returns widget definitions."""
import json

from datadog_case import datadog_case


def case(key):
    base = '/api/v1/dashboard'
    summary = {'id': 'abc-def-ghi', 'title': 'Fixture status', 'layout_type': 'ordered'}
    detail = f"{base}/{summary['id']}"
    note = {'type': 'note', 'content': 'Fixture deployment notes'}
    dashboard = {
        **summary,
        'description': 'Fixture service overview',
        'reflow_type': 'auto',
        'widgets': [{'id': 101, 'definition': note}],
    }

    def get(path, query):
        if path == base and query == {'count': ['100']}:
            return {'dashboards': [summary]}
        if path == detail and not query:
            return dashboard
        return None

    def validate(path, body):
        if path != '/api/unstable/dashboard/widgets/validate':
            return None
        payload = json.loads(body)
        widgets = payload.get('widgets', [])
        if len(widgets) != 1 or payload.get('layout_type') != summary['layout_type']:
            return 400, {'errors': ['unexpected dashboard layout']}
        definition = widgets[0].get('definition', {})
        if any(definition.get(field) != value for field, value in note.items()):
            return 400, {'errors': ['unexpected note widget']}
        return 200, {'results': [{'is_valid': True, 'widget_type': 'note'}]}

    return datadog_case(key, 'dashboard', [summary['id']], [base], [detail], get, validate=validate)
