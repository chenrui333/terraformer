# SPDX-License-Identifier: Apache-2.0
from cloudflare_case import ACCOUNT_ID, cloudflare_case, page


def case(key):
    base = f'/client/v4/accounts/{ACCOUNT_ID}/rum/site_info'
    site = {'site_tag': 'e' * 32, 'host': 'metrics.example.test', 'auto_install': False,
            'created': '2025-01-02T03:04:05Z', 'enabled': True, 'lite': False}
    detail = f"{base}/{site['site_tag']}"

    def get(path, query):
        if path == base + '/list':
            return page(query, 50, site)
        if path == detail and not query:
            return {'result': site}
        return None

    return cloudflare_case(key, 'web_analytics', {'cloudflare_web_analytics_site': [site['site_tag']]},
                           [base + '/list'], [detail], get, account=True)
