# SPDX-License-Identifier: Apache-2.0
"""A forwarding rule without a status code, and a target group without retries."""


def case(key):
    hostname = 'ionos.fixture.test'
    token = 'synthetic-ionos-qualification-token'
    root = '/cloudapi/v6'
    datacenters, groups = f'{root}/datacenters', f'{root}/targetgroups'
    dc_id, alb_id, rule_id, group_id = (f'2d070205-8c77-4ccd-8f50-00000000000{i}' for i in range(1, 5))
    balancers = f'{datacenters}/{dc_id}/applicationloadbalancers'
    rules = f'{balancers}/{alb_id}/forwardingrules'

    def item(kind, path, ident, **properties):
        return {'id': ident, 'type': kind, 'href': f'https://{hostname}{path}/{ident}', 'metadata': {'state': 'AVAILABLE'},
                'properties': properties}

    group = item('target-group', groups, group_id, name='web', algorithm='ROUND_ROBIN', protocol='HTTP', protocolVersion='HTTP1',
                 targets=[{'ip': '10.0.0.10', 'port': 8080, 'weight': 1, 'proxyProtocol': 'none', 'healthCheckEnabled': True,
                           'maintenanceEnabled': False}],
                 healthCheck={'checkTimeout': 2000, 'checkInterval': 2000})
    rule = item('forwarding-rule', rules, rule_id, name='http', protocol='HTTP', listenerIp='192.0.2.80',
                listenerPort=80, clientTimeout=50000, httpRules=[
                    {'name': 'api', 'type': 'FORWARD', 'targetGroup': group_id,
                     'conditions': [{'type': 'PATH', 'condition': 'STARTS_WITH', 'negate': False, 'value': '/api'}]},
                    {'name': 'home', 'type': 'REDIRECT', 'location': 'https://www.example.test', 'dropQuery': False, 'statusCode': 301}])
    collections = {
        datacenters: item('datacenter', datacenters, dc_id, name='inventory', location='de/fra'),
        balancers: item('applicationloadbalancer', balancers, alb_id, name='public', listenerLan=1, targetLan=2),
        rules: rule, groups: group}
    details = {f'{rules}/{rule_id}': rule, f'{groups}/{group_id}': group}

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != hostname or headers.get('Authorization') != f'Bearer {token}':
            return None
        if path in collections:
            return 200, {'id': path, 'type': 'collection', 'items': [collections[path]]}
        return (200, details[path]) if path in details else None

    return dict(args=[key, '--resources=application_loadbalancer_forwardingrule,target_group'], hosts=[hostname],
                env={'IONOS_API_URL': f'https://{hostname}', 'IONOS_TOKEN': token}, sensitive=[token],
                expected={'ionoscloud_application_loadbalancer_forwardingrule': [rule_id], 'ionoscloud_target_group': [group_id]},
                discovery=list(collections), reads=list(details), route=route)
