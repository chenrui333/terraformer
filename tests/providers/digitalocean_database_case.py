# SPDX-License-Identifier: Apache-2.0
"""A database cluster with a pool, a replica and a user, which all return passwords."""


def case(key):
    token = 'fixture-digitalocean-token-only'
    api = 'api.digitalocean.com'
    cluster_id = '9cc10173-e9ea-4176-9dbc-a4cee4c4ff30'
    password, user_password = 'synthetic-admin-password', 'synthetic-user-password'
    network = 'a23a9bb5-174f-42a4-a0a7-fdbcbbee7491'

    def connection(user, secret, database, host='db.example.test'):
        return {'protocol': 'postgresql', 'uri': f'postgresql://{user}:{secret}@{host}:25060/{database}?sslmode=require',
                'database': database, 'host': host, 'port': 25060, 'user': user, 'password': secret, 'ssl': True}

    admin = dict(connection=connection('doadmin', password, 'defaultdb'),
                 private_connection=connection('doadmin', password, 'defaultdb', 'private-db.example.test'))
    cluster = dict(admin, id=cluster_id, name='orders', engine='pg', version='17', size='db-s-1vcpu-1gb', region='nyc3', num_nodes=1,
                   storage_size_mib=10240, status='online', tags=['fixture'], private_network_uuid=network,
                   project_id='4e1bfbc3-dc3e-41f2-a18f-1b4d7ba71679', created_at='2025-01-01T00:00:00Z',
                   maintenance_window={'day': 'monday', 'hour': '02:00:00', 'pending': False})
    pool = dict(name='reporting', user='app', mode='transaction', size=10, db='defaultdb',
                connection=connection('app', user_password, 'reporting'),
                private_connection=connection('app', user_password, 'reporting', 'private-db.example.test'))
    replica = dict(admin, id='9cc10173-e9ea-4176-9dbc-a4cee4c4ff31', name='orders-read', region='nyc3', status='online', size='db-s-1vcpu-1gb',
                   storage_size_mib=10240, tags=['fixture'], private_network_uuid=network, created_at='2025-01-01T00:00:00Z')
    user = dict(name='app', role='normal', password=user_password)
    base = f'/v2/databases/{cluster_id}'
    lists = {'/v2/databases': {'databases': [cluster]}, f'{base}/pools': {'pools': [pool]}, f'{base}/dbs': {'dbs': [{'name': 'defaultdb'}]},
             f'{base}/replicas': {'replicas': [replica]},
             f'{base}/users': {'users': [dict(name='doadmin', role='primary', password=password), user]}}
    details = {base: {'database': cluster}, f'{base}/pools/reporting': {'pool': pool}, f'{base}/replicas/orders-read': {'replica': replica},
               f'{base}/users/app': {'user': user}}

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != 'Bearer ' + token:
            return 401, {'message': 'unauthorized'}
        if path in lists:
            return 200, {**lists[path], 'links': {}, 'meta': {'total': 1}}
        return (200, details[path]) if path in details else None

    return dict(args=[key, '--resources=database_cluster'], hosts=[api], env={'DIGITALOCEAN_TOKEN': token},
                sensitive=[token, password, user_password], route=route, discovery=list(lists), reads=list(details),
                expected={'digitalocean_database_cluster': [cluster_id], 'digitalocean_database_connection_pool': [f'{cluster_id}/reporting'],
                          'digitalocean_database_replica': ['orders-read'], 'digitalocean_database_user': ['app']})
