# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-fastly-token-only'
    api = 'api.fastly.com'
    customer = 'FixtureCustomer1234567'
    listing = '/customer/' + customer + '/users'
    users = [dict(id='FixtureUser12345678901', customer_id=customer, login='engineer@example.test',
                  name='Example Engineer', role='engineer'),
             dict(id='FixtureUser12345678902', customer_id=customer, login='billing@example.test',
                  name='Example Billing', role='billing')]

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Fastly-Key') != token:
            return 401, {'msg': 'unauthorized'}
        if path == listing:
            return 200, users
        for user in users:
            if path == '/user/' + user['id']:
                return 200, user
        return None

    selected = users[0]['id']
    return dict(args=[key, '--resources=user', '--filter=user=' + selected], hosts=[api],
                env={'FASTLY_API_KEY': token, 'FASTLY_CUSTOMER_ID': customer}, sensitive=[token],
                expected={'fastly_user': [selected]}, route=route, discovery=[listing], reads=['/user/' + selected])
