# SPDX-License-Identifier: Apache-2.0

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml


def case(key):
    subnet = 'fixture-cache-private'
    group = 'fixture-redis'
    arn = f'arn:aws:elasticache:{REGION}:{ACCOUNT}'
    subnet_arn = f'{arn}:subnetgroup:{subnet}'
    group_arn = f'{arn}:parametergroup:{group}'
    subnet_xml = f'''<CacheSubnetGroups><CacheSubnetGroup>
      <CacheSubnetGroupName>{subnet}</CacheSubnetGroupName><ARN>{subnet_arn}</ARN>
      <CacheSubnetGroupDescription>Private cache nodes</CacheSubnetGroupDescription>
      <VpcId>vpc-0123456789abcdef0</VpcId><Subnets><Subnet>
      <SubnetIdentifier>subnet-0123456789abcdef0</SubnetIdentifier>
      <SubnetAvailabilityZone><Name>{REGION}a</Name></SubnetAvailabilityZone>
      </Subnet></Subnets></CacheSubnetGroup></CacheSubnetGroups>'''
    group_xml = f'''<CacheParameterGroups><CacheParameterGroup>
      <CacheParameterGroupName>{group}</CacheParameterGroupName><ARN>{group_arn}</ARN>
      <CacheParameterGroupFamily>redis7</CacheParameterGroupFamily><Description>Redis eviction</Description>
      </CacheParameterGroup></CacheParameterGroups>'''
    name = 'fixture-sessions'
    key_arn = f'arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-3333-4444-555555555555'
    subnets = ['subnet-0123456789abcdef0', 'subnet-0123456789abcdef1']
    cache = {
        'ServerlessCacheName': name, 'Description': 'Session store', 'Status': 'available',
        'CreateTime': '2024-01-01T00:00:00Z', 'Engine': 'valkey', 'MajorEngineVersion': '8', 'FullEngineVersion': '8.0.1',
        'ARN': f'{arn}:serverlesscache:{name}', 'KmsKeyId': key_arn, 'UserGroupId': 'fixture-app',
        'SubnetIds': items('SubnetId', *subnets), 'SecurityGroupIds': items('SecurityGroupId', 'sg-0123456789abcdef0'),
        'NetworkType': 'ipv4', 'ConnectionType': 'vpc', 'SnapshotRetentionLimit': 3, 'DailySnapshotTime': '03:00',
        'CacheUsageLimits': {'DataStorage': {'Minimum': 2, 'Maximum': 20, 'Unit': 'GB'},
                             'ECPUPerSecond': {'Minimum': 1000, 'Maximum': 5000}},
        'Endpoint': {'Address': 'fixture-sessions.example.test', 'Port': 6379},
        'ReaderEndpoint': {'Address': 'fixture-sessions.example.test', 'Port': 6380},
    }
    inventory = {f'Describe{name}': f'<{name}/>' for name in (
        'CacheClusters', 'ReplicationGroups', 'Users', 'UserGroups',
    )}
    inventory['DescribeCacheSubnetGroups'] = subnet_xml
    inventory['DescribeCacheParameterGroups'] = '''<CacheParameterGroups><CacheParameterGroup>
      <CacheParameterGroupName>default.redis7</CacheParameterGroupName></CacheParameterGroup>
      </CacheParameterGroups><Marker>custom</Marker>'''

    def respond(action, params):
        if action == 'DescribeGlobalReplicationGroups' and params == {'ShowMemberInfo': 'true'}:
            return '<GlobalReplicationGroups/>'
        if action == 'DescribeServerlessCaches':
            if not params:
                return xml(ServerlessCaches=items('member', {**cache, 'ServerlessCacheName': 'old', 'Status': 'deleting'},
                                                 {**cache, 'ServerlessCacheName': 'new', 'Status': 'creating'}), NextToken='caches-2')
            if params in ({'NextToken': 'caches-2'}, {'ServerlessCacheName': name}):
                return xml(ServerlessCaches=items('member', cache))
        if not params:
            return inventory.get(action)
        if action == 'DescribeCacheSubnetGroups' and params == {'CacheSubnetGroupName': subnet}:
            return subnet_xml
        if action == 'DescribeCacheParameterGroups' and params in ({'Marker': 'custom'}, {'CacheParameterGroupName': group}):
            return group_xml
        if action == 'DescribeCacheParameters' and params == {'CacheParameterGroupName': group, 'Source': 'user'}:
            return '''<Parameters><Parameter><ParameterName>maxmemory-policy</ParameterName>
              <ParameterValue>allkeys-lru</ParameterValue><Source>user</Source><IsModifiable>true</IsModifiable>
              </Parameter></Parameters>'''
        if action == 'ListTagsForResource' and params.get('ResourceName') in (subnet_arn, group_arn, cache['ARN']):
            return '<TagList><Tag><Key>Environment</Key><Value>fixture</Value></Tag></TagList>'
        return None

    def identity(kind, attrs):
        if kind == 'aws_elasticache_serverless_cache':
            limits = attrs['cache_usage_limits'][0]
            if (attrs['name'] != name or attrs['engine'] != 'valkey' or attrs['kms_key_id'] != key_arn
                    or attrs['user_group_id'] != 'fixture-app' or sorted(attrs['subnet_ids']) != subnets
                    or attrs['security_group_ids'] != ['sg-0123456789abcdef0'] or attrs['tags'] != {'Environment': 'fixture'}
                    or attrs['snapshot_retention_limit'] != 3 or attrs['daily_snapshot_time'] != '03:00'
                    or limits['data_storage'] != [{'minimum': 2, 'maximum': 20, 'unit': 'GB'}]
                    or limits['ecpu_per_second'] != [{'minimum': 1000, 'maximum': 5000}]):
                raise RuntimeError('lost serverless network, encryption, backup or usage limits')
        return attrs['id']

    result = query_case(
        key, 'elasticache', 'elasticache', respond,
        expected={'aws_elasticache_parameter_group': [group], 'aws_elasticache_subnet_group': [subnet],
                  'aws_elasticache_serverless_cache': [name]},
        discovery=['DescribeCacheClusters', 'DescribeCacheParameterGroups', 'DescribeCacheSubnetGroups',
                   'DescribeReplicationGroups', 'DescribeGlobalReplicationGroups', 'DescribeServerlessCaches',
                   'DescribeUsers', 'DescribeUserGroups'],
        reads=['DescribeCacheParameterGroups', 'DescribeCacheParameters', 'DescribeCacheSubnetGroups',
               'DescribeServerlessCaches', 'ListTagsForResource'],
    )
    def check_hcl(files):
        text = '\n'.join(files.values())
        if not all(value in text for value in (key_arn, 'fixture-app', 'ecpu_per_second', 'data_storage', '03:00')):
            raise RuntimeError('serverless cache configuration lost encryption, access, limits or snapshots')

    result['check_hcl'] = check_hcl
    result['identity'] = identity
    return result
