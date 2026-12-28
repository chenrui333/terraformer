# SPDX-License-Identifier: Apache-2.0
"""Zone settings without the list of all settings, which Cloudflare ends in 2027."""
from cloudflare_case import ZONE, ZONES, cloudflare_case, page

SETTINGS = f"{ZONES}/{ZONE['id']}/settings"
# Cloudflare has removed the settings brotli and server_side_exclude from this zone.
DEFAULTS = ('always_online', 'always_use_https', 'browser_check', 'cache_level', 'email_obfuscation', 'hotlink_protection',
            'ip_geolocation', 'min_tls_version', 'rocket_loader', 'security_level', 'tls_1_3', 'websockets')
CHANGED = {'min_tls_version': '1.2', 'websockets': 'off'}


def case(key):
    details = {f'{SETTINGS}/{name}': {
        'id': name, 'value': CHANGED.get(name, 'on'), 'editable': True,
        'modified_on': '2025-01-02T03:04:05Z' if name in CHANGED else None} for name in DEFAULTS}

    def get(path, query):
        if path == ZONES:
            return page(query, 50, ZONE)
        return {'result': details[path]} if path in details else None

    fixture = cloudflare_case(key, 'settings', {'cloudflare_zone_setting': sorted(CHANGED)}, [ZONES, *details],
                              [f'{SETTINGS}/{name}' for name in CHANGED], get)
    shared = fixture['route']

    def route(method, host, path, query, headers, body):
        response = shared(method, host, path, query, headers, body)
        if response is None and method == 'GET' and path != SETTINGS and headers.get('Authorization'):
            # The zone has no other settings.
            return 404, {'success': False, 'errors': [{'code': 1, 'message': 'not found'}], 'messages': [], 'result': None}
        return response

    return dict(fixture, route=route)
