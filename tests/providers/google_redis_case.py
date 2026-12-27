# SPDX-License-Identifier: Apache-2.0
"""A Redis instance with AUTH, whose read also fetches the AUTH string."""
from google_case import PROJECT, REGION, adc_case


def case(key):
    host = 'redis.googleapis.com'
    auth = 'synthetic-redis-auth-string'
    base = f'projects/{PROJECT}/locations/{REGION}/instances'
    name = f'{base}/sessions'
    instance = {
        'name': name, 'tier': 'BASIC', 'memorySizeGb': 1, 'host': '10.0.0.3', 'port': 6379, 'redisVersion': 'REDIS_7_2', 'state': 'READY',
        'authorizedNetwork': f'projects/{PROJECT}/global/networks/default', 'connectMode': 'DIRECT_PEERING', 'authEnabled': True,
        'transitEncryptionMode': 'DISABLED', 'locationId': f'{REGION}-b', 'currentLocationId': f'{REGION}-b', 'reservedIpRange': '10.0.0.0/29',
        'readReplicasMode': 'READ_REPLICAS_DISABLED', 'createTime': '2025-01-01T00:00:00Z',
        'persistenceIamIdentity': 'serviceAccount:fixture@example.test', 'persistenceConfig': {'persistenceMode': 'DISABLED'},
        'nodes': [{'id': 'node-0', 'zone': f'{REGION}-b'}],
    }
    fixture = adc_case(key, 'memoryStore', region=REGION, discovery={(host, f'/v1/{base}'): {'instances': [instance]}},
                       reads={(host, f'/v1/{name}'): instance, (host, f'/v1/{name}/authString'): {'authString': auth}},
                       expected={'google_redis_instance': [name]})
    fixture['sensitive'].append(auth)
    return fixture
