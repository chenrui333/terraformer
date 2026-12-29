# SPDX-License-Identifier: Apache-2.0
"""Levels that store some settings, none, and only empty ones."""
import re

from myrasec_case import case as domain_case

# The provider reads each setting that a level does not store as false, zero or
# empty. Written to the configuration, it would override the parent level.
LEVELS = {
    'ALL-42.': {'access_log': True, 'only_https': False, 'balancing_method': 'least_conn'},
    'plain.edge.example.test': {},
    'www.edge.example.test': {'access_log': False, 'keep_image_metadata': []},
}
WANT = {
    'ALL-42.': {'access_log', 'only_https', 'balancing_method'},
    'plain.edge.example.test': set(),
    'www.edge.example.test': {'access_log', 'keep_image_metadata'},
}


def case(key):
    base = domain_case(key)
    host, = base['hosts']
    hosts = [dict(id=index, label=name, value=name + '.', domainName='edge.example.test') for index, name in enumerate(WANT, 7) if index > 7]
    settings = {f'/domain/42/{name}/settings': level for name, level in LEVELS.items()}
    domain_route = base['route']

    def route(method, name, path, query, headers, body):
        if method == 'GET' and name == host and headers.get('Authorization', '').startswith('MYRA '):
            if path in ('/domain/42/subdomains', '/subdomains'):
                return 200, {'error': False, 'pageSize': 250, 'page': 1, 'count': len(hosts), 'data': hosts}
            if path in settings:
                level = settings[path]
                return 200, level if 'flat' in query else {'domain': level, 'parent': {'access_log': True, 'only_https': True}}
            if path == '/domains':  # The provider searches by name.
                query = {'page': ['1'], 'pageSize': ['250']}
        return domain_route(method, name, path, query, headers, body)

    def check_hcl(files):
        found = {}
        for text in files.values():
            for body in re.findall(r'^resource "myrasec_settings" .*?\{\n(.*?)^\}', text, re.M | re.S):
                values = dict(re.findall(r'^  (\w+)\s*= (.*)$', body, re.M))
                level = values.pop('subdomain_name').strip('"')
                found[level] = set(values)
        if found != WANT:
            raise RuntimeError(f'an import wrote other settings than each level stores: {found}')

    return dict(base, args=[key, '--resources=settings'], route=route, check_hcl=check_hcl,
                expected={'myrasec_settings': ['0', '8', '9']},
                discovery=['/domains', '/domain/42/subdomains', *settings], reads=list(settings))
