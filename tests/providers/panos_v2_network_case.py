# SPDX-License-Identifier: Apache-2.0
"""PAN-OS v2 interfaces, VLANs, virtual routers and static routes on a firewall."""
from panos_xml import DEVICE, SECRET, build, entry, members, named


LOCATION = {'ngfw': {'ngfw_device': 'localhost.localdomain'}}
LINK = '<link-speed>auto</link-speed><link-duplex>auto</link-duplex><link-state>auto</link-state>'
AUTO = {'link_speed': 'auto', 'link_duplex': 'auto', 'link_state': 'auto'}
MSS = ('<adjust-tcp-mss><enable>yes</enable><ipv4-mss-adjustment>40</ipv4-mss-adjustment>'
       '<ipv6-mss-adjustment>60</ipv6-mss-adjustment></adjust-tcp-mss>')
DISTANCES = {'static': 10, 'static_ipv6': 10, 'ospf_int': 30, 'ospf_ext': 110, 'ospfv3_int': 30, 'ospfv3_ext': 110,
             'ibgp': 200, 'ebgp': 20, 'rip': 120}
OSPF = {'metric': 10, 'priority': 1, 'hello_interval': 10, 'dead_counts': 4, 'retransmit_interval': 5, 'transit_delay': 1,
        'gr_delay': 10}


def numbers(values):
    return ''.join(f"<{name.replace('_', '-')}>{value}</{name.replace('_', '-')}>" for name, value in values.items())


V4 = {
    'Default': ('<nexthop><ip-address>192.0.2.254</ip-address></nexthop><interface>ethernet1/1</interface><metric>10</metric>'
                '<destination>0.0.0.0/0</destination><route-table><unicast/></route-table><path-monitor><enable>yes</enable>'
                '<failure-condition>any</failure-condition><hold-time>2</hold-time><monitor-destinations>'
                + entry('Gateway', '<enable>yes</enable><source>192.0.2.1/24</source><destination>192.0.2.254</destination>'
                        '<interval>3</interval><count>5</count>') + '</monitor-destinations></path-monitor>',
                {'nexthop': {'ip_address': '192.0.2.254'}, 'interface': 'ethernet1/1', 'metric': 10, 'destination': '0.0.0.0/0',
                 'route_table': {'unicast': {}}, 'path_monitor': {
                     'enable': True, 'failure_condition': 'any', 'hold_time': 2, 'monitor_destinations': [
                         {'name': 'Gateway', 'enable': True, 'source': '192.0.2.1/24', 'destination': '192.0.2.254',
                          'interval': 3, 'count': 5}]}}),
    'Blackhole': ('<nexthop><discard/></nexthop><metric>200</metric><admin-dist>250</admin-dist>'
                  '<destination>198.51.100.0/24</destination><bfd><profile>None</profile></bfd>',
                  {'nexthop': {'discard': {}}, 'metric': 200, 'admin_dist': 250, 'destination': '198.51.100.0/24',
                   'bfd': {'profile': 'None'}}),
}
V6 = {'Default': ('<nexthop><ipv6-address>2001:db8::fe</ipv6-address></nexthop><metric>10</metric><destination>::/0</destination>',
                  {'nexthop': {'ipv6_address': '2001:db8::fe'}, 'metric': 10, 'destination': '::/0'})}
ROUTES = ('<routing-table><ip><static-route>' + ''.join(entry(name, xml) for name, (xml, _) in V4.items()) + '</static-route></ip>'
          '<ipv6><static-route>' + ''.join(entry(name, xml) for name, (xml, _) in V6.items()) + '</static-route></ipv6></routing-table>')


def network(base):
    path = base + '/network/'
    ethernet, routers = path + 'interface/ethernet/entry', path + 'virtual-router/entry'
    objects = {
        ('panos_ethernet_interface', ethernet, 'ethernet1/1'): (
            LINK + '<comment>Uplink ${wan}</comment><layer3><ip>' + entry('192.0.2.1/24', '') + '</ip><mtu>1500</mtu>'
            '<interface-management-profile>Ping</interface-management-profile><lldp><enable>no</enable></lldp>' + MSS
            + '<ipv6><enabled>yes</enabled><interface-id>EUI-64</interface-id><address>'
            + entry('2001:db8::1/64', '<enable-on-interface>yes</enable-on-interface><prefix/><advertise><enable>yes</enable>'
                    '<valid-lifetime>2592000</valid-lifetime><preferred-lifetime>604800</preferred-lifetime></advertise>')
            + '</address></ipv6><units>' + entry('ethernet1/1.10', '<tag>10</tag>') + '</units></layer3>',
            {**AUTO, 'comment': 'Uplink ${wan}', 'layer3': {
                'ips': [{'name': '192.0.2.1/24'}], 'mtu': 1500, 'interface_management_profile': 'Ping', 'lldp': {'enable': False},
                'adjust_tcp_mss': {'enable': True, 'ipv4_mss_adjustment': 40, 'ipv6_mss_adjustment': 60},
                'ipv6': {'enabled': True, 'interface_id': 'EUI-64', 'addresses': [
                    {'name': '2001:db8::1/64', 'enable_on_interface': True, 'prefix': {}, 'advertise': {
                        'enable': True, 'valid_lifetime': '2592000', 'preferred_lifetime': '604800'}}]}}}),
        ('panos_ethernet_interface', ethernet, 'ethernet1/2'): (
            LINK + '<aggregate-group>ae1</aggregate-group><lacp><port-priority>100</port-priority></lacp>',
            {**AUTO, 'aggregate_group': 'ae1', 'lacp': {'port_priority': 100}}),
        ('panos_ethernet_interface', ethernet, 'ethernet1/3'): (LINK + '<tap/>', {**AUTO, 'tap': {}}),
        ('panos_ethernet_interface', ethernet, 'ethernet1/4'): (LINK + '<layer2/>', {**AUTO, 'layer2': {}}),
        ('panos_aggregate_interface', path + 'interface/aggregate-ethernet/entry', 'ae1'): (
            '<layer3><ip>' + entry('198.51.100.1/24', '') + '</ip><lacp><enable>yes</enable><fast-failover>no</fast-failover>'
            '<mode>active</mode><transmission-rate>fast</transmission-rate><system-priority>32768</system-priority>'
            '<max-ports>8</max-ports><high-availability><passive-pre-negotiation>yes</passive-pre-negotiation></high-availability>'
            '</lacp></layer3>',
            {'layer3': {'ip': [{'name': '198.51.100.1/24'}], 'lacp': {
                'enable': True, 'fast_failover': False, 'mode': 'active', 'transmission_rate': 'fast', 'system_priority': 32768,
                'max_ports': 8, 'high_availability': {'passive_pre_negotiation': True}}}}),
        ('panos_loopback_interface', path + 'interface/loopback/units/entry', 'loopback.10'): (
            '<ip>' + entry('203.0.113.1/32', '') + entry('203.0.113.2/32', '') + '</ip>' + MSS + '<comment>Router ID</comment>',
            {'ip': [{'name': '203.0.113.1/32'}, {'name': '203.0.113.2/32'}], 'comment': 'Router ID',
             'adjust_tcp_mss': {'enable': True, 'ipv4_mss_adjustment': 40, 'ipv6_mss_adjustment': 60}}),
        ('panos_tunnel_interface', path + 'interface/tunnel/units/entry', 'tunnel.5'): (
            '<ip>' + entry('10.255.0.1/30', '') + '</ip><mtu>1400</mtu><comment>Branch</comment>',
            {'ip': [{'name': '10.255.0.1/30'}], 'mtu': 1400, 'comment': 'Branch'}),
        ('panos_vlan_interface', path + 'interface/vlan/units/entry', 'vlan.20'): (
            '<ip>' + entry('10.20.0.1/24', '') + '</ip><arp>' + entry('10.20.0.9', '<hw-address>00:00:5e:00:53:01</hw-address>'
                                                                     '<interface>ethernet1/4</interface>')
            + '</arp><df-ignore>no</df-ignore>',
            {'ip': [{'name': '10.20.0.1/24'}], 'df_ignore': False,
             'arp': [{'name': '10.20.0.9', 'hw_address': '00:00:5e:00:53:01', 'interface': 'ethernet1/4'}]}),
        ('panos_vlan', path + 'vlan/entry', 'Users'): (
            members('interface', 'ethernet1/4') + '<virtual-interface><interface>vlan.20</interface></virtual-interface>',
            {'interfaces': ['ethernet1/4'], 'virtual_interface': {'interface': 'vlan.20'}}),
        ('panos_virtual_router', routers, 'Core'): (
            members('interface', 'loopback.10', 'ethernet1/1') + f'<admin-dists>{numbers(DISTANCES)}</admin-dists>'
            '<ecmp><enable>yes</enable><max-path>2</max-path><symmetric-return>yes</symmetric-return><algorithm><ip-hash>'
            '<src-only>no</src-only><use-port>yes</use-port><hash-seed>0</hash-seed></ip-hash></algorithm></ecmp>'
            '<protocol><ospf><enable>yes</enable><router-id>203.0.113.1</router-id><area>'
            + entry('0.0.0.0', '<type><normal/></type><interface>' + entry(
                'ethernet1/1', f'<enable>yes</enable><passive>no</passive>{numbers(OSPF)}<link-type><broadcast/></link-type>')
                    + '</interface>') + '</area></ospf><redist-profile>'
            + entry('Connected', '<priority>10</priority><filter>' + members('type', 'connect') + '</filter><action><redist/></action>')
            + '</redist-profile></protocol>' + ROUTES,
            {'interfaces': ['loopback.10', 'ethernet1/1'], 'administrative_distances': DISTANCES,
             'ecmp': {'enable': True, 'max_paths': 2, 'symmetric_return': True,
                      'algorithm': {'ip_hash': {'src_only': False, 'use_port': True, 'hash_seed': 0}}},
             'protocol': {
                 'ospf': {'enable': True, 'router_id': '203.0.113.1', 'area': [
                     {'name': '0.0.0.0', 'type': {'normal': {}}, 'interface': [
                         {'name': 'ethernet1/1', 'enable': True, 'passive': False, **OSPF, 'link_type': {'broadcast': {}}}]}]},
                 'redist_profile': [{'name': 'Connected', 'priority': 10, 'filter': {'type': ['connect']},
                                     'action': {'redist': {}}}]}}),
    }
    for version, table, routes in (('ipv4', 'ip', V4), ('ipv6', 'ipv6', V6)):
        for name, (xml, attributes) in routes.items():
            objects[f'panos_virtual_router_static_route_{version}',
                    f"{named(routers, 'Core')}/routing-table/{table}/static-route/entry", name] = (
                        xml, {'virtual_router': 'Core', **attributes})
    skipped = [
        (ethernet, entry('ethernet1/5', LINK + f'<layer3><pppoe><username>isp</username><password>{SECRET}</password></pppoe></layer3>')),
        (ethernet, entry('ethernet1/6', LINK + '<layer3><ddns-config><ddns-vendor-config>' + entry('key', f'<value>{SECRET}</value>')
                         + '</ddns-vendor-config></ddns-config></layer3>')),
        (ethernet, entry('ethernet1/7', LINK + '<tap/>', ' ptpl="edge" src="tpl"')),
        (ethernet, entry('ethernet1/8', LINK + '<comment ptpl="edge" src="tpl">Pushed</comment><tap/>')),
        # The provider requires exactly one interface mode.
        (ethernet, entry('ethernet1/10', LINK)),
        (path + 'interface/aggregate-ethernet/entry', entry('ae2', '<comment>Spare</comment>')),
        # Every device has this unused router.
        (routers, entry('default', '<protocol><bgp><enable>no</enable></bgp></protocol>')),
        # Neither the router nor its routes are local.
        (routers, entry('Pushed', ROUTES, ' ptpl="edge" src="tpl"')),
        (routers, entry('Private', members('interface', 'tunnel.5') + '<protocol><bgp><auth-profile>'
                        + entry('Peer', f'<secret>{SECRET}</secret>') + '</auth-profile></bgp></protocol>')),
    ]
    incomplete = [(ethernet, 'ethernet1/9', '<link-state>auto</link-state><tap/>')]
    return objects, skipped, incomplete


def case(provider):
    objects, skipped, incomplete = network(DEVICE)
    return build(provider, ['--ngfw', '--resources=*'], 'PA-VM', LOCATION, objects, skipped, incomplete)
