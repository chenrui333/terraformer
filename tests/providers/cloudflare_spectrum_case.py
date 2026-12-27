# SPDX-License-Identifier: Apache-2.0
"""Spectrum applications, whose origin port is a number or a range without a type in the schema."""
from cloudflare_case import ACCOUNT_ID, ZONE, ZONES, cloudflare_case, page


def case(key):
    zone = f"{ZONES}/{ZONE['id']}"
    account = f'/client/v4/accounts/{ACCOUNT_ID}'
    apps = f'{zone}/spectrum/apps'
    common = {'argo_smart_routing': False, 'ip_firewall': True, 'proxy_protocol': 'off', 'tls': 'off', 'traffic_type': 'direct',
              'edge_ips': {'type': 'dynamic', 'connectivity': 'all'}, 'created_on': '2025-01-02T03:04:05Z',
              'modified_on': '2025-01-02T03:04:05Z'}
    applications = [
        {**common, 'id': '1' * 32, 'protocol': 'tcp/22', 'dns': {'type': 'CNAME', 'name': 'ssh.example.test'},
         'origin_dns': {'name': 'origin.example.test', 'type': '', 'ttl': 600}, 'origin_port': 22},
        {**common, 'id': '2' * 32, 'protocol': 'tcp/1000-1010', 'dns': {'type': 'CNAME', 'name': 'range.example.test'},
         'origin_dns': {'name': 'origin.example.test', 'type': 'A', 'ttl': 1200}, 'origin_port': '1000-1010'},
        {**common, 'id': '3' * 32, 'protocol': 'tcp/25', 'dns': {'type': 'ADDRESS', 'name': 'mail.example.test'},
         'origin_direct': ['tcp://192.0.2.1:25'], 'edge_ips': {'type': 'static', 'ips': ['198.51.100.1']}},
    ]
    details = {f"{apps}/{app['id']}": app for app in applications}
    empty = [f'{zone}/addressing/regional_hostnames', f'{zone}/web3/hostnames', f'{account}/addressing/address_maps',
             f'{account}/mnm/rules', f'{account}/magic/sites']

    def get(path, query):
        if path in details:
            return {'result': details[path]}
        if path == ZONES:
            return page(query, 50, ZONE)
        if path == apps:
            return page(query, 50, *applications)
        return page(query, 50) if path in empty else None

    return cloudflare_case(
        key, 'network_edge', {'cloudflare_spectrum_application': [app['id'] for app in applications]},
        [ZONES, apps, *empty], list(details), get, account=True,
    )
