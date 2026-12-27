# SPDX-License-Identifier: Apache-2.0
"""A Turnstile widget, whose read returns its secret."""
from cloudflare_case import ACCOUNT_ID, cloudflare_case


def case(key):
    sitekey, secret = '0x4AAFIXTURESITEKEY', 'synthetic-turnstile-secret'
    base = f'/client/v4/accounts/{ACCOUNT_ID}/challenges/widgets'
    widget = {'sitekey': sitekey, 'name': 'login', 'mode': 'managed', 'domains': ['example.test'], 'region': 'world', 'bot_fight_mode': False,
              'clearance_level': 'no_clearance', 'ephemeral_id': False, 'offlabel': False, 'created_on': '2025-01-01T00:00:00Z',
              'modified_on': '2025-01-01T00:00:00Z'}
    detail = f'{base}/{sitekey}'

    def get(path, query):
        if path == base:
            items = [widget] if query.get('page') == ['1'] else []
            return {'result': items, 'result_info': {'page': 1, 'per_page': 50, 'count': len(items), 'total_count': 1}}
        return {'result': {**widget, 'secret': secret}} if path == detail else None

    fixture = cloudflare_case(key, 'turnstile', {'cloudflare_turnstile_widget': [sitekey]}, [base], [detail], get, account=True)
    fixture['sensitive'].append(secret)
    return fixture
