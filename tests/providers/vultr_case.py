# SPDX-License-Identifier: Apache-2.0


def case(key):
    token = 'fixture-vultr-token-only'
    api = 'api.vultr.com'
    vpc_id = 'e142db1e-7dc5-4a79-ab4e-bd6f3bb7659e'
    group_id = '6b1e81cc-075a-46d0-9163-9b31aa401c93'
    created = '2025-01-01T00:00:00+00:00'
    vpc = dict(id=vpc_id, region='ewr', description='Qualification network', v4_subnet='10.20.0.0',
               v4_subnet_mask=24, date_created=created)
    group = dict(id=group_id, description='Qualification firewall', date_created=created,
                 date_modified=created, instance_count=0, rule_count=1, max_rule_count=50)
    rule = dict(id=101, action='accept', ip_type='v4', protocol='tcp', port='443',
                subnet='192.0.2.0', subnet_size=24, notes='HTTPS', source='')
    base = '/v2/firewalls/' + group_id
    meta = {'total': 1, 'links': {'next': '', 'prev': ''}}

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != 'Bearer ' + token:
            return 401, {'error': 'unauthorized'}
        if path == '/v2/vpcs':
            return 200, {'vpcs': [vpc], 'meta': meta}
        if path == '/v2/vpcs/' + vpc_id:
            return 200, {'vpc': vpc}
        if path == '/v2/firewalls':
            return 200, {'firewall_groups': [group], 'meta': meta}
        if path == base:
            return 200, {'firewall_group': group}
        if path == base + '/rules':
            return 200, {'firewall_rules': [rule], 'meta': meta}
        if path == base + '/rules/101':
            return 200, {'firewall_rule': rule}
        return None

    return dict(args=[key, '--resources=vpc,firewall_group'], hosts=[api], env={'VULTR_API_KEY': token},
                sensitive=[token], route=route, discovery=['/v2/vpcs', '/v2/firewalls', base + '/rules'],
                reads=['/v2/vpcs/' + vpc_id, base, base + '/rules/101'],
                expected={'vultr_vpc': [vpc_id], 'vultr_firewall_group': [group_id], 'vultr_firewall_rule': ['101']})
