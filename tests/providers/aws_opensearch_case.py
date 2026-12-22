# SPDX-License-Identifier: Apache-2.0

import json

from aws_api import ACCOUNT, REGION, api_case


def case(key):
    domains = '/2021-01-01/domain'
    base = '/2021-01-01/opensearch'
    endpoints = f'{base}/vpcEndpoints'
    describe = f'{endpoints}/describe'
    active = 'vpce-0123456789abcdef0'
    deleting = 'vpce-0123456789abcdef1'
    domain = f'arn:aws:es:{REGION}:111122223333:domain/shared-logs'

    def endpoint(identifier):
        return {
            'VpcEndpointId': identifier, 'VpcEndpointOwner': ACCOUNT, 'DomainArn': domain,
            'Status': 'ACTIVE' if identifier == active else 'DELETING',
        }

    def handle(method, host, path, query, body):
        if method == 'GET' and not body:
            # The consumer owns the interface endpoint but not the shared domain.
            if path == domains and query == {'engineType': ['OpenSearch']}:
                return 200, {'DomainNames': []}
            if path == endpoints:
                if not query:
                    return 200, {'VpcEndpointSummaryList': [endpoint(deleting)], 'NextToken': 'second'}
                if query == {'nextToken': ['second']}:
                    return 200, {'VpcEndpointSummaryList': [endpoint(active)]}
        if method != 'POST' or query:
            return None
        request = json.loads(body)
        if path == describe and request in ({'VpcEndpointIds': [deleting, active]}, {'VpcEndpointIds': [active]}):
            return 200, {'VpcEndpoints': [{
                **endpoint(identifier), 'Endpoint': f'{identifier}.example.test',
                'VpcOptions': {'VPCId': 'vpc-0123456789abcdef0', 'SubnetIds': ['subnet-0123456789abcdef0'],
                               'SecurityGroupIds': ['sg-0123456789abcdef0'], 'AvailabilityZones': [REGION + 'a']},
            } for identifier in request['VpcEndpointIds']], 'VpcEndpointErrors': []}
        if path in (f'{base}/cc/inboundConnection/search', f'{base}/cc/outboundConnection/search') and not request:
            return 200, {'Connections': []}
        return None

    return api_case(key, 'opensearch', 'es', handle, expected={'aws_opensearch_vpc_endpoint': [active]},
                    discovery=[domains, endpoints, describe, f'{base}/cc/inboundConnection/search',
                               f'{base}/cc/outboundConnection/search'], reads=[describe])
