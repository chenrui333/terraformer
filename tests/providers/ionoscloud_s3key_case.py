# SPDX-License-Identifier: Apache-2.0
"""An Object Storage key, whose read returns the secret."""


def case(key):
    hostname = 'ionos.fixture.test'
    token = 'synthetic-ionos-qualification-token'
    secret = 'synthetic-object-storage-secret'
    users = '/cloudapi/v6/um/users'
    user_id, key_id = '2d070205-8c77-4ccd-8f50-000000000001', '00e2100d8ad9cb1e0001'
    keys = f'{users}/{user_id}/s3keys'
    detail = f'{keys}/{key_id}'

    def item(kind, path, ident, **properties):
        return {'id': ident, 'type': kind, 'href': f'https://{hostname}{path}/{ident}', 'metadata': {}, 'properties': properties}

    user = item('user', users, user_id, firstname='Fixture', lastname='User', email='user@example.test')
    storage_key = item('s3key', keys, key_id, secretKey=secret, active=True)
    collections = {users: user, keys: storage_key}

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != hostname or headers.get('Authorization') != f'Bearer {token}':
            return None
        if path in collections:
            return 200, {'id': path, 'type': 'collection', 'items': [collections[path]]}
        return (200, storage_key) if path == detail else None

    return dict(args=[key, '--resources=s3_key'], hosts=[hostname], env={'IONOS_API_URL': f'https://{hostname}', 'IONOS_TOKEN': token},
                sensitive=[token, secret], expected={'ionoscloud_s3_key': [key_id]}, discovery=list(collections), reads=[detail], route=route)
