# SPDX-License-Identifier: Apache-2.0
"""PAN-OS XML config discovery and independent v2 provider reads."""
from base64 import b64encode
import json
from urllib.parse import parse_qs

from panos_xml import present


HOST = 'firewall.example.test'
KEY = 'panos-local-fixture-key'
ROOT = "/config/devices/entry[@name='localhost.localdomain']/vsys/entry[@name='vsys2']"
PATH = ROOT + '/address/entry'
GROUP_PATH = ROOT + '/address-group/entry'
GROUP = ('<entry name="Servers"><static><member>Web_01</member><member>Web-01</member></static>'
         '<description>Web tier</description><tag><member>blue</member></tag></entry>')
ADDRESSES = {'Web-01': '<ip-netmask>192.0.2.1/32</ip-netmask>', 'Web_01': '<fqdn>web.example.test</fqdn>'}
SERVICE_PATH = ROOT + '/service/entry'
SERVICE_GROUP_PATH = ROOT + '/service-group/entry'
APPLICATION_GROUP_PATH = ROOT + '/application-group/entry'
TAG_PATH = ROOT + '/tag/entry'
ZONE_PATH = ROOT + '/zone/entry'
ZONES = {
    'DMZ': ('<network><layer3><member>ethernet1/4</member><member>ethernet1/3</member></layer3>'
            '<enable-packet-buffer-protection>no</enable-packet-buffer-protection></network>'
            '<enable-user-identification>yes</enable-user-identification>'
            '<user-acl><include-list><member>192.0.2.0/24</member></include-list><exclude-list/></user-acl>'),
    'Transit': '<network><tunnel/></network>',
    'Unassigned': '<network><layer3/></network><device-acl/>',
}
LOCATION = {'vsys': {'ngfw_device': 'localhost.localdomain', 'name': 'vsys2'}}
RULE_PATH = ROOT + '/rulebase/security/rules/entry'
RULE_NAMES = ['Z-Web', 'A-Deny']
POSITION = {'where': 'after', 'pivot': 'Prefix', 'directly': True}
GUARD_TEXT = 'unselected-rule-content'
RULE_MATCH = ('<rule-type>universal</rule-type><from><member>Inside</member></from><to><member>DMZ</member></to>'
              '<source><member>any</member></source><destination><member>Web_01</member><member>Web-01</member></destination>'
              '<source-user><member>any</member></source-user><category><member>any</member></category>'
              '<log-end>yes</log-end><disabled>no</disabled>')
RULES = {
    'Prefix': f'<description>{GUARD_TEXT}</description><action>deny</action>',
    'Z-Web': RULE_MATCH + '<action>allow</action><application><member>ssl</member></application>'
             '<service><member>AppHTTPS</member></service><tag><member>blue</member><member>amber</member></tag>',
    'A-Deny': RULE_MATCH + '<action>deny</action><application><member>any</member></application>'
              '<service><member>any</member></service>',
    'Suffix': f'<description>{GUARD_TEXT}</description><action>drop</action>',
}
RULE_XML = {name: f'<entry name="{name}" uuid="a475c13c-8139-4c2d-8cba-67abe85998c{i}">{value}</entry>'
            for i, (name, value) in enumerate(RULES.items())}
NAT_PATH = ROOT + '/rulebase/nat/rules/entry'
NAT_NAMES = ['Z-Out', 'A-Static', 'M-Web']
NAT_MATCH = ('<nat-type>ipv4</nat-type><service>any</service><to-interface>any</to-interface>'
             '<from><member>Inside</member></from><to><member>DMZ</member></to>'
             '<source><member>Web_01</member><member>Web-01</member></source><destination><member>any</member></destination>')
NAT = {
    'Prefix': f'<description>{GUARD_TEXT}</description>',
    'Z-Out': NAT_MATCH + '<source-translation><dynamic-ip-and-port><interface-address><interface>ethernet1/1</interface>'
             '<ip>192.0.2.1/24</ip></interface-address></dynamic-ip-and-port></source-translation>'
             '<tag><member>blue</member><member>amber</member></tag>',
    'A-Static': NAT_MATCH + '<source-translation><static-ip><translated-address>Web-01</translated-address>'
                '<bi-directional>yes</bi-directional></static-ip></source-translation><disabled>yes</disabled>',
    'M-Web': NAT_MATCH + '<destination-translation><translated-address>Web_01</translated-address>'
             '<translated-port>8443</translated-port></destination-translation>',
    'Suffix': f'<description>{GUARD_TEXT}</description>',
}
NAT_XML = {name: f'<entry name="{name}" uuid="b475c13c-8139-4c2d-8cba-67abe85998c{i}" admin="ops" dirtyId="4">{value}</entry>'
           for i, (name, value) in enumerate(NAT.items())}
NAT_RULE = {'nat_type': 'ipv4', 'service': 'any', 'to_interface': 'any', 'source_zones': ['Inside'], 'destination_zone': ['DMZ'],
            'source_addresses': ['Web_01', 'Web-01'], 'destination_addresses': ['any']}
NAT_RULES = [
    {'name': 'Z-Out', **NAT_RULE, 'tag': ['blue', 'amber'], 'source_translation': {'dynamic_ip_and_port': {
        'interface_address': {'interface': 'ethernet1/1', 'ip': '192.0.2.1/24'}}}},
    {'name': 'A-Static', **NAT_RULE, 'disabled': True, 'source_translation': {'static_ip': {
        'translated_address': 'Web-01', 'bi_directional': 'yes'}}},
    {'name': 'M-Web', **NAT_RULE, 'destination_translation': {'translated_address': 'Web_01', 'translated_port': 8443}},
]
TAGS = '<tag><member>blue</member><member>amber</member></tag>'
OBJECTS = {
    SERVICE_PATH: {
        'AppHTTPS': ('<protocol><tcp><port>443,8443-8445</port><source-port>1024-65535</source-port>'
                     '<override><yes><timeout>90</timeout><halfclose-timeout>20</halfclose-timeout>'
                     '<timewait-timeout>10</timewait-timeout></yes></override></tcp></protocol>'
                     '<description>Web traffic</description>' + TAGS),
        'RemoteDNS': '<protocol><udp><port>53</port></udp></protocol>',
    },
    APPLICATION_GROUP_PATH: {
        'Browser': ('<members><member>web-browsing</member><member>NestedApps</member><member>ssl</member>'
                    '</members><disable-override>yes</disable-override>'),
        'NestedApps': '<members><member>dns</member></members>',
    },
    SERVICE_GROUP_PATH: {
        'Applications': ('<members><member>RemoteDNS</member><member>Nested</member><member>AppHTTPS</member>'
                         '<member>service-https</member></members><disable-override>no</disable-override>' + TAGS),
    },
    TAG_PATH: {
        'blue': '<color>color3</color><comments>Web tier</comments>',
        'amber': '<color>color42</color>',
    },
}
# Unsupported or unselected variants deliberately have no provider read route.
SKIPS = {
    SERVICE_PATH: ('<entry name="Mixed"><protocol><tcp><port>80</port></tcp><udp><port>53</port></udp></protocol></entry>'
                   '<entry name="service-https"><protocol><tcp><port>443</port></tcp></protocol></entry>'),
    SERVICE_GROUP_PATH: '<entry name="Empty"><members/></entry>',
    APPLICATION_GROUP_PATH: ('<entry name="Empty"><members/></entry>'
                             '<entry name="Invalid"><members><member>ssl</member></members><disable-override>bad</disable-override></entry>'
                             '<entry name="Unselected"><members><member>dns</member></members></entry>'),
    TAG_PATH: '<entry name="Reserved"><color>color18</color></entry>',
}
READS = {f"{path}[@name='{name}']": f'<entry name="{name}">{value}</entry>'
         for path, objects in OBJECTS.items() for name, value in objects.items()}
READS.update({f"{ZONE_PATH}[@name='{name}']": f'<entry name="{name}">{value}</entry>' for name, value in ZONES.items()})


def operation(path, body):
    fields = parse_qs(body.decode())
    if path == '/api' and fields.get('type') == ['config'] and fields.get('action') == ['get']:
        return fields['xpath'][0]
    return path


def route(method, host, path, query, headers, body):
    fields = parse_qs(body.decode())
    if method != 'POST' or host != HOST or path != '/api':
        return None
    if fields.get('key') != [KEY] and headers.get('X-PAN-KEY') != KEY:
        return None
    xpath = operation(path, body)
    if fields.get('type') == ['op'] and '<system>' in fields['cmd'][0]:
        data = '<system><model>PA-VM</model><sw-version>11.1.0</sw-version></system>'
    elif xpath == PATH + '/@name':
        # There is deliberately no read endpoint for the unselected address.
        data = ''.join(f'<entry name="{name}"/>' for name in [*ADDRESSES, 'Unselected'])
    elif xpath == ZONE_PATH:
        data = ''.join(READS[f"{ZONE_PATH}[@name='{name}']"] for name in ZONES) + '<entry name="Edge" ptpl="edge" src="tpl"/>'
    elif xpath == RULE_PATH + '/@name':
        data = ''.join(f'<entry name="{name}"/>' for name in RULES)
    elif xpath == NAT_PATH + '/@name':
        data = ''.join(f'<entry name="{name}"/>' for name in NAT)
    elif xpath == NAT_PATH:
        data = ''.join(NAT_XML.values())
    elif xpath in [f"{NAT_PATH}[@name='{name}']" for name in NAT_NAMES]:
        data = NAT_XML[xpath.split("'")[-2]]
    elif xpath == RULE_PATH:
        # ReadMany on the real plugin reads the full collection, not individual rules.
        data = ''.join(RULE_XML.values())
    elif xpath == f"{RULE_PATH}[@name='Z-Web']":
        data = RULE_XML['Z-Web']
    elif xpath == f"{RULE_PATH}[@name='A-Deny']":
        data = RULE_XML['A-Deny']
    elif xpath == GROUP_PATH:
        data = GROUP + '<entry name="Dynamic"><dynamic><filter>blue</filter></dynamic></entry>'
    elif xpath == GROUP_PATH + "[@name='Servers']":
        data = GROUP
    elif xpath in OBJECTS:
        data = ''.join(READS[f"{xpath}[@name='{name}']"] for name in OBJECTS[xpath]) + SKIPS[xpath]
    elif xpath in READS:
        data = READS[xpath]
    else:
        for name, value in ADDRESSES.items():
            if xpath == f"{PATH}[@name='{name}']":
                data = f'<entry name="{name}">{value}<tag><member>blue</member></tag></entry>'
                break
        else:
            return None
    return 200, f'<response status="success"><result>{data}</result></response>', {'Content-Type': 'text/xml'}


def identity(kind, attrs):
    location = {k: v for k, v in attrs['location'].items() if v is not None}
    if 'id' in attrs or location != LOCATION:
        raise RuntimeError(f'unexpected {kind} location or synthetic id')
    if kind == 'panos_address_group' and (attrs['static'] != ['Web_01', 'Web-01'] or attrs.get('dynamic') is not None
                                         or attrs['tag'] != ['blue'] or attrs['description'] != 'Web tier'):
        raise RuntimeError('incorrect static address group configuration')
    if kind == 'panos_service':
        tcp, udp = attrs['protocol']['tcp'], attrs['protocol']['udp']
        if attrs['name'] == 'AppHTTPS':
            if (udp is not None or attrs['tags'] != ['blue', 'amber'] or attrs['description'] != 'Web traffic'
                    or tcp != {'destination_port': '443,8443-8445', 'source_port': '1024-65535',
                               'override': {'timeout': 90, 'halfclose_timeout': 20, 'timewait_timeout': 10}}):
                raise RuntimeError('incorrect TCP service configuration')
        elif tcp is not None or udp['destination_port'] != '53' or udp['override'] is not None:
            raise RuntimeError('incorrect UDP service configuration')
    if kind == 'panos_service_group' and (attrs['members'] != ['RemoteDNS', 'Nested', 'AppHTTPS', 'service-https']
                                         or attrs['tags'] != ['blue', 'amber'] or attrs['disable_override'] != 'no'):
        raise RuntimeError('incorrect service group configuration')
    if kind == 'panos_application_group':
        expected = {'Browser': (['web-browsing', 'NestedApps', 'ssl'], 'yes'), 'NestedApps': (['dns'], None)}
        if (attrs['members'], attrs['disable_override']) != expected[attrs['name']]:
            raise RuntimeError('incorrect application group members or override')
    if kind == 'panos_administrative_tag':
        expected = {'blue': ('color3', 'Web tier'), 'amber': ('color42', None)}
        if (attrs['color'], attrs['comments']) != expected[attrs['name']]:
            raise RuntimeError('incorrect administrative tag configuration')
    if kind == 'panos_security_policy_rules':
        if attrs['position'] != POSITION or [rule['name'] for rule in attrs['rules']] != RULE_NAMES:
            raise RuntimeError('incorrect security rule ownership, order or placement')
        for rule in attrs['rules']:
            actual = {key: value for key, value in rule.items() if value is not None}
            expected = {'name': rule['name'], 'rule_type': 'universal', 'source_zones': ['Inside'],
                        'destination_zones': ['DMZ'], 'source_addresses': ['any'], 'destination_addresses': ['Web-01', 'Web_01'],
                        'category': ['any'], 'source_users': ['any'], 'disabled': False, 'log_end': True}
            if rule['name'] == 'Z-Web':
                expected.update(action='allow', applications=['ssl'], services=['AppHTTPS'], tag=['blue', 'amber'])
            else:
                expected.update(action='deny', applications=['any'], services=['any'])
            if actual != expected:
                raise RuntimeError('incorrect refreshed security rule configuration')
        return 'vsys2/Z-Web:A-Deny'
    if kind == 'panos_nat_policy_rules':
        if attrs['position'] != POSITION or present(attrs['rules']) != NAT_RULES:
            raise RuntimeError('incorrect NAT rule ownership, order, placement or translation')
        return 'vsys2/' + ':'.join(NAT_NAMES)
    if kind == 'panos_zone':
        network = {k: v for k, v in attrs['network'].items() if v is not None}
        expected = {
            'DMZ': {'layer3': ['ethernet1/4', 'ethernet1/3'], 'enable_packet_buffer_protection': False},
            'Transit': {'tunnel': {}},
            'Unassigned': {'layer3': []},
        }
        if network != expected[attrs['name']]:
            raise RuntimeError('incorrect zone network mode or membership')
        if attrs['name'] == 'DMZ' and (attrs['enable_user_identification'] is not True or
                                       attrs['user_acl'] != {'include_list': ['192.0.2.0/24'], 'exclude_list': []}):
            raise RuntimeError('incorrect zone identification or ACL')
        if attrs['name'] == 'Unassigned' and attrs['device_acl'] is None:
            raise RuntimeError('lost empty device ACL')
    return 'vsys2/' + attrs['name']


def case(provider):
    # Test canonicalization of external importer JSON, including key order.
    tag_ids = ':'.join(b64encode(json.dumps({'name': name, 'location': LOCATION}).encode()).decode()
                       for name in ('blue', 'amber'))
    rule_id, nat_id = (b64encode(json.dumps({'location': LOCATION, 'names': names, 'position': POSITION}).encode()).decode()
                       for names in (RULE_NAMES, NAT_NAMES))
    return {
        'hosts': [HOST], 'env': {'PANOS_HOSTNAME': HOST, 'PANOS_API_KEY': KEY}, 'sensitive': [KEY, GUARD_TEXT, 'Suffix'],
        # Make the order check the first discovery denied by the failure pass.
        'args': [provider, '--panos-v2', '--resources=security_policy_rules,nat_policy_rules,addresses,address_groups,application_groups,'
                 'services,service_groups,tags,zones',
                 '--filter=panos_security_policy_rules=' + rule_id, '--filter=panos_nat_policy_rules=' + nat_id,
                 '--vsys=vsys2', '--filter=Type=zone;Name=name;Value=DMZ:Transit:Unassigned',
                 '--filter=Type=address;Name=name;Value=Web-01:Web_01',
                 '--filter=Type=address_group;Name=name;Value=Servers',
                 '--filter=Type=application_group;Name=name;Value=Browser:NestedApps',
                 '--filter=Type=service;Name=name;Value=AppHTTPS:RemoteDNS',
                 # No name is requested, so the empty group is skipped and not an error.
                 '--filter=Type=service_group;Name=disable_override;Value=no',
                 '--filter=panos_administrative_tag=' + tag_ids],
        'operation': operation, 'route': route, 'identity': identity,
        'discovery': [PATH + '/@name', GROUP_PATH, ZONE_PATH, *OBJECTS, RULE_PATH + '/@name',
                      *(f"{RULE_PATH}[@name='{name}']" for name in RULE_NAMES), NAT_PATH + '/@name',
                      *(f"{NAT_PATH}[@name='{name}']" for name in NAT_NAMES)],
        'reads': [f"{PATH}[@name='{name}']" for name in ADDRESSES] + [GROUP_PATH + "[@name='Servers']", *READS, RULE_PATH, NAT_PATH],
        'expected': {'panos_address': ['vsys2/Web-01', 'vsys2/Web_01'], 'panos_address_group': ['vsys2/Servers'],
                     'panos_application_group': ['vsys2/Browser', 'vsys2/NestedApps'],
                     'panos_service': ['vsys2/AppHTTPS', 'vsys2/RemoteDNS'], 'panos_service_group': ['vsys2/Applications'],
                     'panos_administrative_tag': ['vsys2/amber', 'vsys2/blue'],
                     'panos_zone': ['vsys2/DMZ', 'vsys2/Transit', 'vsys2/Unassigned'],
                     'panos_security_policy_rules': ['vsys2/Z-Web:A-Deny'],
                     'panos_nat_policy_rules': ['vsys2/Z-Out:A-Static:M-Web']},
    }
