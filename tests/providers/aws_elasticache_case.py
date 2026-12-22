# SPDX-License-Identifier: Apache-2.0

from aws_api import ACCOUNT, REGION, query_case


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
    inventory = {f'Describe{name}': f'<{name}/>' for name in (
        'CacheClusters', 'ReplicationGroups', 'GlobalReplicationGroups', 'ServerlessCaches', 'Users', 'UserGroups',
    )}
    inventory['DescribeCacheSubnetGroups'] = subnet_xml
    inventory['DescribeCacheParameterGroups'] = '''<CacheParameterGroups><CacheParameterGroup>
      <CacheParameterGroupName>default.redis7</CacheParameterGroupName></CacheParameterGroup>
      </CacheParameterGroups><Marker>custom</Marker>'''

    def respond(action, params):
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
        if action == 'ListTagsForResource' and params.get('ResourceName') in (subnet_arn, group_arn):
            return '<TagList><Tag><Key>Environment</Key><Value>fixture</Value></Tag></TagList>'
        return None

    return query_case(
        key, 'elasticache', 'elasticache', respond,
        expected={'aws_elasticache_parameter_group': [group], 'aws_elasticache_subnet_group': [subnet]},
        discovery=['DescribeCacheClusters', 'DescribeCacheParameterGroups', 'DescribeCacheSubnetGroups',
                   'DescribeReplicationGroups', 'DescribeGlobalReplicationGroups', 'DescribeServerlessCaches',
                   'DescribeUsers', 'DescribeUserGroups'],
        reads=['DescribeCacheParameterGroups', 'DescribeCacheParameters', 'DescribeCacheSubnetGroups', 'ListTagsForResource'],
    )
