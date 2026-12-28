# SPDX-License-Identifier: Apache-2.0
"""Narrow, mixed typed selections with no permission to list collections or siblings."""
from google_case import PROJECT, REGION, adc_case


def case(key):
    sql = 'sqladmin.googleapis.com'
    pubsub = 'pubsub.googleapis.com'
    instance = f'/sql/v1beta4/projects/{PROJECT}/instances/orders'
    database = f'{instance}/databases/archive'
    subscription = f'projects/{PROJECT}/subscriptions/archive'
    routes = {
        (sql, instance): {
            'kind': 'sql#instance', 'project': PROJECT, 'name': 'orders', 'region': REGION, 'state': 'RUNNABLE',
            'databaseVersion': 'POSTGRES_16', 'instanceType': 'CLOUD_SQL_INSTANCE',
            'settings': {'tier': 'db-custom-2-7680', 'activationPolicy': 'ALWAYS'},
        },
        (sql, database): {
            'kind': 'sql#database', 'project': PROJECT, 'instance': 'orders', 'name': 'archive',
            'charset': 'UTF8', 'collation': 'en_US.UTF8', 'selfLink': f'https://{sql}{database}',
        },
        (pubsub, f'/v1/{subscription}'): {
            'name': subscription, 'topic': f'projects/{PROJECT}/topics/events', 'state': 'ACTIVE',
            'ackDeadlineSeconds': 30, 'messageRetentionDuration': '604800s', 'expirationPolicy': {'ttl': '2678400s'},
        },
    }
    fixture = adc_case(key, 'cloudsql,pubsub', discovery=routes, reads=routes, expected={
        'google_sql_database': ['orders:archive'], 'google_pubsub_subscription': ['archive'],
    })
    fixture['args'].extend([
        "--filter=google_sql_database='unrelated:archive':'orders:archive'",
        '--filter=Type=sql_database;Name=instance;Value=orders',
        '--filter=pubsub_subscription=archive:unrelated',
        '--filter=Type=google_pubsub_subscription;Name=name;Value=archive',
    ])
    fixture['strict_exempt'] = {'not-found': 'the filters on other fields exclude the unrelated IDs before any request'}
    return fixture
