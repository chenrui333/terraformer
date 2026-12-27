# SPDX-License-Identifier: Apache-2.0
"""A cache without backups, which only the Premium tier has."""
from azurerm_case import BASE, GROUP_ID, GROUP_LIST, arm_case, managed


def case(key):
    version = '2024-11-01'
    caches = '/providers/Microsoft.Cache/redis'
    cache_id = GROUP_ID + caches + '/fixture-cache'
    cache = {'id': cache_id, 'name': 'fixture-cache', 'type': 'Microsoft.Cache/Redis', 'location': 'eastus', 'properties': {
        'provisioningState': 'Succeeded', 'redisVersion': '6.0', 'sku': {'name': 'Standard', 'family': 'C', 'capacity': 1},
        'enableNonSslPort': False, 'minimumTlsVersion': '1.2', 'publicNetworkAccess': 'Enabled',
        'hostName': 'fixture-cache.redis.cache.windows.net', 'port': 6379, 'sslPort': 6380, 'disableAccessKeyAuthentication': False, 'redisConfiguration': {
            'maxclients': '1000', 'maxmemory-reserved': '125', 'maxfragmentationmemory-reserved': '125', 'maxmemory-delta': '125',
            'maxmemory-policy': 'volatile-lru'}}}
    schedule = {'id': cache_id + '/patchSchedules/default', 'name': 'fixture-cache/default', 'type': 'Microsoft.Cache/Redis/PatchSchedules',
                'properties': {'scheduleEntries': []}}
    keys = {'primaryKey': 'fixture-redis-primary', 'secondaryKey': 'fixture-redis-secondary'}
    return arm_case(['--resources=redis'],
                    {BASE + caches: (version, [managed(cache)], [cache]), **GROUP_LIST},
                    version, [cache, schedule], {'azurerm_redis_cache': [cache_id]},
                    actions={cache_id + '/listKeys': (version, keys)})
