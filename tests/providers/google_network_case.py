# SPDX-License-Identifier: Apache-2.0
"""VPC firewall rules, routers with Cloud NAT and static routes; subnet and peering routes stay with Google."""
from google_case import COMPUTE, COMPUTE_ROOT, REGION, SELF, adc_case, pages


def case(key):
    network = f'{SELF}/global/networks/fixture-regional'
    region = f'{SELF}/regions/{REGION}'
    subnet = f'{region}/subnetworks/fixture-apps'

    def item(kind, collection, name, **fields):
        return {'kind': f'compute#{kind}', 'id': str(4567890123456789000 + len(name)), 'name': name,
                'creationTimestamp': '2025-01-01T00:00:00.000-08:00',
                'selfLink': f'{SELF}/{collection}/{name}', 'network': network, **fields}

    ingress = item('firewall', 'global/firewalls', 'allow-https', direction='INGRESS', priority=900,
                   sourceRanges=['203.0.113.0/24'], targetTags=['web'], disabled=False,
                   allowed=[{'IPProtocol': 'tcp', 'ports': ['443', '8443']}], logConfig={'enable': False})
    egress = item('firewall', 'global/firewalls', 'deny-smtp', direction='EGRESS', priority=1000,
                  destinationRanges=['0.0.0.0/0'], disabled=False, denied=[{'IPProtocol': 'tcp', 'ports': ['25']}],
                  logConfig={'enable': True, 'metadata': 'EXCLUDE_ALL_METADATA'})
    nat = {'name': 'egress', 'type': 'PUBLIC', 'natIpAllocateOption': 'MANUAL_ONLY',
           'natIps': [f'{region}/addresses/nat-a'], 'sourceSubnetworkIpRangesToNat': 'LIST_OF_SUBNETWORKS',
           'subnetworks': [{'name': subnet, 'sourceIpRangesToNat': ['PRIMARY_IP_RANGE']}],
           'minPortsPerVm': 128, 'enableDynamicPortAllocation': False, 'enableEndpointIndependentMapping': False,
           'endpointTypes': ['ENDPOINT_TYPE_VM'], 'logConfig': {'enable': True, 'filter': 'ERRORS_ONLY'}}
    edge = item('router', f'regions/{REGION}/routers', 'edge', region=region, nats=[nat], bgp={
        'asn': 64514, 'advertiseMode': 'CUSTOM', 'advertisedGroups': ['ALL_SUBNETS'],
        'advertisedIpRanges': [{'range': '198.51.100.0/24', 'description': 'partner'}], 'keepaliveInterval': 20})
    # NAT names are only unique within their router.
    batch = item('router', f'regions/{REGION}/routers', 'batch', region=region, nats=[{
        'name': 'egress', 'type': 'PUBLIC', 'natIpAllocateOption': 'AUTO_ONLY',
        'sourceSubnetworkIpRangesToNat': 'ALL_SUBNETWORKS_ALL_IP_RANGES', 'enableEndpointIndependentMapping': False,
        'enableDynamicPortAllocation': False, 'endpointTypes': ['ENDPOINT_TYPE_VM']}])
    appliance = item('route', 'global/routes', 'via-appliance', routeType='STATIC', destRange='172.16.0.0/12',
                     nextHopIp='10.32.0.9', priority=800, tags=['inspect'])
    internet = item('route', 'global/routes', 'egress-direct', routeType='STATIC', destRange='0.0.0.0/0',
                    nextHopGateway=f'{SELF}/global/gateways/default-internet-gateway', priority=1000)
    # The provider has no argument for either next hop, and neither route can be deleted.
    managed = [item('route', 'global/routes', 'default-route-8d5e2c71f0a94b36', routeType='SUBNET',
                    destRange='10.32.0.0/24', nextHopNetwork=network, priority=0,
                    description='Default local route to the subnetwork 10.32.0.0/24.'),
               item('route', 'global/routes', 'peering-route-41c7a5b2e8d06f93', nextHopPeering='shared-services',
                    destRange='10.200.0.0/16', priority=0)]
    collections = {'global/firewalls': [ingress, egress], f'regions/{REGION}/routers': [edge, batch],
                   'global/routes': [appliance, internet]}
    discovery = {(COMPUTE, f'{COMPUTE_ROOT}/{c}'): pages('items', items[:1], items[1:]) for c, items in collections.items()}
    discovery[COMPUTE, f'{COMPUTE_ROOT}/global/routes'] = pages('items', [managed[0], appliance], [managed[1], internet])

    def identity(kind, attrs):
        fields = {'google_compute_firewall': ('name', 'direction', 'priority'),
                  'google_compute_router': ('id', 'name', 'region'),
                  'google_compute_router_nat': ('id', 'router', 'nat_ip_allocate_option', 'min_ports_per_vm'),
                  'google_compute_route': ('name', 'dest_range', 'next_hop_ip', 'priority')}[kind]
        return '|'.join(str(attrs[field]) for field in fields)

    fixture = adc_case(
        key, 'firewall,routers,routes', region=REGION, discovery=discovery,
        reads={(COMPUTE, f'{COMPUTE_ROOT}/{c}/{item["name"]}'): item for c, items in collections.items() for item in items},
        expected={
            'google_compute_firewall': ['allow-https|INGRESS|900', 'deny-smtp|EGRESS|1000'],
            'google_compute_router': [f'batch|batch|{REGION}', f'edge|edge|{REGION}'],
            'google_compute_router_nat': [f'terraformer-fixture/{REGION}/batch/egress|batch|AUTO_ONLY|0',
                                          f'terraformer-fixture/{REGION}/edge/egress|edge|MANUAL_ONLY|128'],
            'google_compute_route': ['egress-direct|0.0.0.0/0||1000', 'via-appliance|172.16.0.0/12|10.32.0.9|800'],
        })
    fixture['identity'] = identity
    return fixture
