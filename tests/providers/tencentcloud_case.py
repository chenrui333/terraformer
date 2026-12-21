# SPDX-License-Identifier: Apache-2.0
import json


def case(key):
    region = 'ap-guangzhou'
    secret_id = 'AKIDfixtureTencentOnly'
    secret_key = 'fixture-tencent-secret-only'
    network = 'vpc.tencentcloudapi.com'
    tags = 'tag.tencentcloudapi.com'
    vpc_id = 'vpc-abcdefgh'
    subnet_id = 'subnet-abcdefgh'
    table_id = 'rtb-abcdefgh'
    created = '2025-01-01 00:00:00'
    vpc = dict(VpcId=vpc_id, VpcName='qualification', CidrBlock='10.20.0.0/16', CreatedTime=created,
               IsDefault=False, EnableMulticast=False, DnsServerSet=['183.60.83.19', '183.60.82.98'])
    subnet = dict(VpcId=vpc_id, SubnetId=subnet_id, SubnetName='private', CidrBlock='10.20.1.0/24',
                  Zone=region + '-3', RouteTableId=table_id, AvailableIpAddressCount=250, CdcId='',
                  CreatedTime=created, IsDefault=False, EnableBroadcast=False)
    table = dict(VpcId=vpc_id, RouteTableId=table_id, RouteTableName='default', Main=True, CreatedTime=created)

    def operation(path, body):
        # Both SDKs POST to /. Provider reads filter by the discovered ID.
        request = json.loads(body)
        filters = request.get('Filters') or []
        if not filters:
            return 'tags' if 'ResourceIds' in request else 'inventory'
        if len(filters) == 1:
            return filters[0]['Name']
        return 'route-table'

    def route(method, host, path, query, headers, body):
        if method != 'POST' or path != '/' or 'Credential=' + secret_id + '/' not in headers.get('Authorization', ''):
            return None
        action = headers.get('X-TC-Action')
        request = json.loads(body)
        filters = {f['Name']: f['Values'] for f in request.get('Filters') or []}
        if host == tags and action == 'DescribeResourceTagsByResourceIds':
            if request.get('ResourceIds') != [subnet_id] or request.get('ResourceRegion') != region:
                return None
            result = dict(Tags=[], TotalCount=0)
        elif host == network and headers.get('X-TC-Region') == region:
            if action == 'DescribeVpcs' and filters in ({}, {'vpc-id': [vpc_id]}):
                result = dict(VpcSet=[vpc], TotalCount=1)
            elif action == 'DescribeSubnets' and filters in ({}, {'subnet-id': [subnet_id]}):
                result = dict(SubnetSet=[subnet], TotalCount=1)
            elif action == 'DescribeRouteTables' and filters == {'vpc-id': [vpc_id], 'association.main': ['true']}:
                result = dict(RouteTableSet=[table], TotalCount=1)
            else:
                return None
        else:
            return None
        return 200, {'Response': dict(result, RequestId='12345678-1234-1234-1234-123456789012')}

    return dict(args=[key, '--regions=' + region, '--resources=vpc,subnet'], hosts=[network, tags],
                env={'TENCENTCLOUD_SECRET_ID': secret_id, 'TENCENTCLOUD_SECRET_KEY': secret_key},
                sensitive=[secret_id, secret_key], operation=operation, route=route, discovery=['inventory'],
                reads=['vpc-id', 'subnet-id', 'route-table', 'tags'],
                expected={'tencentcloud_vpc': [vpc_id], 'tencentcloud_subnet': [subnet_id]})
