# SPDX-License-Identifier: Apache-2.0
"""Only the ID intersection may be read; Synthetics owns the second monitor."""
from datadog_dashboard_case import case as dashboard_case
from datadog_monitor_case import case as monitor_case


def case(key):
    dashboard = dashboard_case(key)
    monitor = monitor_case(key, direct=True)
    direct = ['/api/v1/monitor/90123', '/api/v1/monitor/90124']

    def combine(dashboard_route, monitor_route):
        def route(method, host, path, query, headers, body):
            if path in ('/api/v1/monitor', '/api/v1/dashboard'):
                return None
            target = monitor_route if path in (*direct, direct[0] + '/validate') else dashboard_route
            return target(method, host, path, query, headers, body)
        return route

    return dict(dashboard, args=[key, '--resources=dashboard,monitor',
                                '--filter=dashboard=abc-def-ghi:other', '--filter=dashboard=abc-def-ghi',
                                '--filter=monitor=90123:90124:90125', '--filter=monitor=90123:90124'],
                discovery=[*direct, *dashboard['reads'], '/api/v2/current_user'],
                reads=dashboard['reads'] + monitor['reads'],
                strict_exempt={'provider-managed': 'Synthetics owns the second monitor'},
                expected={**dashboard['expected'], **monitor['expected']},
                route=combine(dashboard['route'], monitor['route']),
                other_account=lambda: combine(dashboard['other_account'](), monitor['other_account']()))
