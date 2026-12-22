# SPDX-License-Identifier: Apache-2.0
"""Two load balancers with equal child names, one scale set NAT rule and one AKS load balancer."""
from azurerm_case import BASE, GROUP_ID, arm_case
from azurerm_privatedns_case import GROUPS


def case(key):
    listing, version = '2025-05-01', '2025-07-01'
    children = ('backendAddressPools', 'probes', 'loadBalancingRules', 'inboundNatRules', 'outboundRules')
    kinds = dict(zip(children, ('backend_address_pool', 'probe', 'rule', 'nat_rule', 'outbound_rule')))
    balancers, discovery, reads = [], {}, []
    expected = {f'azurerm_lb_{kind}': [] for kind in kinds.values()}
    expected['azurerm_lb'] = []

    def balancer(root, name):
        return {'id': f'{root}/providers/Microsoft.Network/loadBalancers/{name}', 'name': name, 'location': 'eastus',
                'type': 'Microsoft.Network/loadBalancers', 'sku': {'name': 'Standard', 'tier': 'Regional'}}

    for name in ('edge', 'internal'):
        lb = balancer(GROUP_ID, name)
        root = lb['id']

        def child(collection, label, **properties):
            return {'id': f'{root}/{collection}/{label}', 'name': label, 'type': 'Microsoft.Network/loadBalancers/' + collection,
                    'properties': {'provisioningState': 'Succeeded', **properties}}

        front = {'id': root + '/frontendIPConfigurations/public'}
        pool, probe = {'id': root + '/backendAddressPools/web'}, {'id': root + '/probes/ready'}
        rule = {'frontendIPConfiguration': front, 'protocol': 'Tcp', 'enableTcpReset': True, 'idleTimeoutInMinutes': 15}
        owned = {
            'backendAddressPools': [child('backendAddressPools', 'web', loadBalancingRules=[{'id': root + '/loadBalancingRules/https'}])],
            'probes': [child('probes', 'ready', protocol='Https', port=8443, requestPath='/ready', intervalInSeconds=5,
                             numberOfProbes=2, probeThreshold=1, noHealthyBackendsBehavior='AllProbedDown')],
            'loadBalancingRules': [child('loadBalancingRules', 'https', **rule, frontendPort=443, backendPort=8443, backendAddressPool=pool,
                                         probe=probe, enableFloatingIP=False, disableOutboundSnat=True, loadDistribution='SourceIP')],
            'inboundNatRules': [child('inboundNatRules', 'ssh', **rule, frontendPort=2222, backendPort=22, enableFloatingIP=False),
                                child('inboundNatRules', 'range', **rule, frontendPortRangeStart=5000, frontendPortRangeEnd=5010,
                                      frontendPort=0, backendPort=3389, enableFloatingIP=False, backendAddressPool=pool)],
            'outboundRules': [child('outboundRules', 'egress', frontendIPConfigurations=[front], backendAddressPool=pool,
                                    protocol='All', enableTcpReset=True, idleTimeoutInMinutes=10, allocatedOutboundPorts=1024)],
        }
        scale_set = child('inboundNatRules', 'pool.0', **rule, frontendPort=50000, backendPort=22, backendIPConfiguration={
            'id': GROUP_ID + '/providers/Microsoft.Compute/virtualMachineScaleSets/web/virtualMachines/0/networkInterfaces/nic/ipConfigurations/ip'})
        lb['properties'] = {
            'provisioningState': 'Succeeded', **owned, 'inboundNatRules': [*owned['inboundNatRules'], scale_set],
            'frontendIPConfigurations': [{**front, 'name': 'public', 'properties': {
                'privateIPAllocationMethod': 'Dynamic',
                'publicIPAddress': {'id': f'{GROUP_ID}/providers/Microsoft.Network/publicIPAddresses/{name}'}}}]}
        balancers.append(lb)
        reads += [lb, *owned['backendAddressPools']]
        for collection in children:
            items = owned[collection] + ([scale_set] if collection == 'inboundNatRules' else [])
            discovery[f'{root}/{collection}'] = (listing, items[:1], items[1:])
        expected['azurerm_lb'].append(f'{root}|Standard|public')
        for collection, value in (('backendAddressPools', ''), ('probes', '8443|/ready'), ('loadBalancingRules', '443|SourceIP'),
                                  ('outboundRules', '1024|All')):
            item = owned[collection][0]
            expected[f'azurerm_lb_{kinds[collection]}'].append(f'{item["id"]}|{root}|{value}')
        expected['azurerm_lb_nat_rule'] += [f'{root}/inboundNatRules/range|{root}|0|5010', f'{root}/inboundNatRules/ssh|{root}|2222|0']
    cluster = balancer(GROUPS[1]['id'], 'kubernetes')
    discovery[f'{BASE}/providers/Microsoft.Network/loadBalancers'] = (listing, [cluster, balancers[0]], balancers[1:])
    discovery[BASE + '/resourcegroups'] = ('2025-04-01', GROUPS)
    fixture = arm_case(['--resources=load_balancer'], discovery, version, reads, expected)

    def identity(kind, attrs):
        if kind == 'azurerm_lb':
            return f'{attrs["id"]}|{attrs["sku"]}|{attrs["frontend_ip_configuration"][0]["name"]}'
        fields = {'azurerm_lb_backend_address_pool': (), 'azurerm_lb_probe': ('port', 'request_path'),
                  'azurerm_lb_rule': ('frontend_port', 'load_distribution'), 'azurerm_lb_nat_rule': ('frontend_port', 'frontend_port_end'),
                  'azurerm_lb_outbound_rule': ('allocated_outbound_ports', 'protocol')}[kind]
        return f'{attrs["id"]}|{attrs["loadbalancer_id"]}|' + '|'.join(str(attrs[field]) for field in fields)

    fixture['identity'] = identity
    return fixture
