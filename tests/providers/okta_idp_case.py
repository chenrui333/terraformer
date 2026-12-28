# SPDX-License-Identifier: Apache-2.0
"""SAML identity providers in one page, although Okta accepts a smaller one."""
from okta_case import case as group_case


def case(key):
    fixture = group_case(key)
    base, host = fixture['route'], fixture['hosts'][0]
    collection = '/api/v1/idps'
    providers = [{
        'id': f'0oafixture000000000{index}', 'type': 'SAML2', 'name': name, 'status': 'ACTIVE', 'issuerMode': 'DYNAMIC',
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
    } for index, name in enumerate(('contractors', 'partners'), 1)]
    details = {f"{collection}/{item['id']}": item for item in providers}

    def route(method, hostname, path, query, headers, body):
        if method != 'GET' or hostname != host:
            return None
        if path == '/.well-known/okta-organization':
            return 200, {'id': '00ofixture0000000001', 'pipeline': 'v1'}
        if headers.get('Authorization') != 'SSWS ' + fixture['env']['OKTA_API_TOKEN']:
            return None
        if path == collection and query.get('type') == ['SAML2'] and 'limit' not in query:
            return 200, providers
        if path in details:
            return 200, details[path]
        if path == '/api/v1/mappings':
            return 200, []  # Okta has not mapped the profiles to a user type.
        return base(method, hostname, path, query, headers, body)

    return dict(fixture, args=[key, '--resources=okta_idp_saml'], expected={'okta_idp_saml': [item['id'] for item in providers]},
                discovery=[collection], reads=list(details), route=route)
