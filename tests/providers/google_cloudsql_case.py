# SPDX-License-Identifier: Apache-2.0
"""Cloud SQL v1beta4: repeated database names under two paginated primaries."""
from google_case import PROJECT, REGION, adc_case, pages


def case(key):
    host = 'sqladmin.googleapis.com'
    path = f'/sql/v1beta4/projects/{PROJECT}/instances'
    instances = []
    discovery, reads = {}, {}
    for name in ['orders-east', 'orders-west']:
        instance_path = f'{path}/{name}'
        instance = {
            'kind': 'sql#instance', 'project': PROJECT, 'name': name, 'region': REGION,
            'connectionName': f'{PROJECT}:{REGION}:{name}', 'state': 'RUNNABLE',
            'instanceType': 'CLOUD_SQL_INSTANCE', 'databaseVersion': 'POSTGRES_16',
            'backendType': 'SECOND_GEN', 'selfLink': f'https://{host}{instance_path}',
            'sqlNetworkArchitecture': 'NEW_NETWORK_ARCHITECTURE',
            'settings': {
                'tier': 'db-custom-2-7680', 'edition': 'ENTERPRISE', 'settingsVersion': '8',
                'pricingPlan': 'PER_USE', 'dataDiskType': 'PD_SSD', 'dataDiskSizeGb': '30',
                'availabilityType': 'ZONAL', 'activationPolicy': 'ALWAYS', 'storageAutoResize': True,
                'ipConfiguration': {'ipv4Enabled': False, 'privateNetwork': f'projects/{PROJECT}/global/networks/apps',
                                    'sslMode': 'ENCRYPTED_ONLY'},
                'userLabels': {'component': name},
            },
        }
        instances.append(instance)
        reads[host, instance_path] = instance
        db_path = f'{instance_path}/databases'
        db = {'kind': 'sql#database', 'instance': name, 'project': PROJECT, 'name': 'orders',
              'charset': 'UTF8', 'collation': 'en_US.UTF8', 'selfLink': f'https://{host}{db_path}/orders'}
        discovery[host, db_path] = {'kind': 'sql#databasesList', 'items': [{**db, 'name': 'postgres'}, db]}
        reads[host, f'{db_path}/orders'] = db
    pending = {**instances[0], 'name': 'provisioning', 'state': 'PENDING_CREATE'}
    discovery[host, path] = pages('items', [instances[0], pending], [instances[1]])
    return adc_case(key, 'cloudsql', discovery=discovery, reads=reads, expected={
        'google_sql_database_instance': ['orders-east', 'orders-west'],
        'google_sql_database': ['orders-east:orders', 'orders-west:orders'],
    })
