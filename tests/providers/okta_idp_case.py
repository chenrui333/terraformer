# SPDX-License-Identifier: Apache-2.0
"""SAML identity providers, one of them inactive, in one page of the largest size."""
import re

from okta_case import case as group_case


def case(key):
    fixture = group_case(key)
    base, host = fixture['route'], fixture['hosts'][0]
    collection = '/api/v1/idps'
    providers = [{
        'id': f'0oafixture000000000{index}', 'type': 'SAML2', 'name': name, 'status': status, 'issuerMode': 'DYNAMIC',
        'created': '2025-01-01T00:00:00.000Z', 'lastUpdated': '2025-01-02T00:00:00.000Z',
        'protocol': {
            'type': 'SAML2',
            'endpoints': {'sso': {'url': f'https://{name}.example.test/sso', 'binding': 'HTTP-POST',
                                  'destination': f'https://{name}.example.test/sso'},
                          'acs': {'binding': 'HTTP-POST', 'type': 'INSTANCE'}},
            'algorithms': {'request': {'signature': {'algorithm': 'SHA-256', 'scope': 'REQUEST'}},
                           'response': {'signature': {'algorithm': 'SHA-256', 'scope': 'ANY'}}},
            'credentials': {'trust': {'issuer': f'urn:{name}', 'audience': 'https://www.okta.com/saml2/fixture', 'kid': f'kid-{index}'}},
            'settings': {'nameFormat': 'urn:oasis:names:tc:SAML:1.1:nameid-format:unspecified', 'honorPersistentNameId': True}},
        'policy': {
            'provisioning': {'action': 'AUTO', 'profileMaster': False, 'groups': {'action': 'NONE'},
                             'conditions': {'deprovisioned': {'action': 'NONE'}, 'suspended': {'action': 'NONE'}}},
            'accountLink': {'action': 'AUTO'},
            'subject': {'userNameTemplate': {'template': 'idpuser.subjectNameId'}, 'filter': '(\\S+@example\\.test)', 'matchType': 'USERNAME',
                        'format': ['urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress']},
            'maxClockSkew': 120000, 'trustClaims': False},
    } for index, (name, status) in enumerate((('contractors', 'ACTIVE'), ('partners', 'INACTIVE')), 1)]
    details = {f"{collection}/{item['id']}": item for item in providers}

    def route(method, hostname, path, query, headers, body):
        if method != 'GET' or hostname != host:
            return None
        if path == '/.well-known/okta-organization':
            return 200, {'id': '00ofixture0000000001', 'pipeline': 'v1'}
        if headers.get('Authorization') != 'SSWS ' + fixture['env']['OKTA_API_TOKEN']:
            return None
        if path == collection and query.get('type') == ['SAML2'] and query.get('limit') == ['200']:
            return 200, providers
        if path in details:
            return 200, details[path]
        if path == '/api/v1/mappings':
            return 200, []  # Okta has not mapped the profiles to a user type.
        return base(method, hostname, path, query, headers, body)

    def check_hcl(files):
        text = '\n'.join(files.values())
        for item in providers:
            block = re.search(r'resource "okta_idp_saml" "[^"]*%s[^"]*" \{(.*?)\n\}' % item['name'], text, re.S)
            if not block or not re.search(r'\n  status +=\s+"%s"' % item['status'], block[1]):
                raise SystemExit(f"{item['name']}: the configuration does not have the status {item['status']}")

    return dict(fixture, args=[key, '--resources=okta_idp_saml'], expected={'okta_idp_saml': [item['id'] for item in providers]},
                discovery=[collection], reads=list(details), route=route, check_hcl=check_hcl)
