# SPDX-License-Identifier: Apache-2.0
"""PAN-OS v2 policy objects and security profiles in a firewall vsys."""
from panos_xml import DEVICE, SECRET, build, entry, members


VSYS = DEVICE + "/vsys/entry[@name='vsys2']"
LOCATION = {'vsys': {'name': 'vsys2', 'ngfw_device': 'localhost.localdomain'}}
PATTERN = '<pattern-match><context>http-req-host-header</context><pattern>app\\.example\\.test</pattern></pattern-match>'


def policy_objects(base):
    """Objects that the provider supports in a vsys and in a device group."""
    lists, profiles = base + '/external-list/entry', base + '/profiles/'
    objects = {
        ('panos_application', base + '/application/entry', 'Inventory'): (
            '<default>' + members('port', 'tcp/8443', 'tcp/9443') + '</default><category>business-systems</category>'
            '<subcategory>management</subcategory><technology>client-server</technology><risk>2</risk>'
            '<timeout>60</timeout><evasive-behavior>no</evasive-behavior><signature>'
            + entry('Host', '<and-condition>' + entry('And 1', '<or-condition>' + entry('Or 1', f'<operator>{PATTERN}</operator>')
                                                      + '</or-condition>')
                    + '</and-condition><scope>protocol-data-unit</scope><order-free>no</order-free>') + '</signature>',
            {'default': {'port': ['tcp/8443', 'tcp/9443']}, 'category': 'business-systems', 'subcategory': 'management',
             'technology': 'client-server', 'risk': 2, 'timeout': 60, 'evasive_behavior': False,
             'signature': [{'name': 'Host', 'scope': 'protocol-data-unit', 'order_free': False, 'and_condition': [
                 {'name': 'And 1', 'or_condition': [{'name': 'Or 1', 'operator': {'pattern_match': {
                     'context': 'http-req-host-header', 'pattern': 'app\\.example\\.test'}}}]}]}]}),
        ('panos_custom_url_category', profiles + 'custom-url-category/entry', 'Partners'): (
            members('list', 'z.example.test/', 'a.example.test/') + '<type>URL List</type><description>Cost ${center}</description>',
            {'list': ['z.example.test/', 'a.example.test/'], 'type': 'URL List', 'description': 'Cost ${center}'}),
        ('panos_dynamic_user_group', base + '/dynamic-user-group/entry', 'Risky'): (
            "<filter>'risky' or 'guest'</filter>" + members('tag', 'blue', 'amber') + '<description>Users</description>',
            {'filter': "'risky' or 'guest'", 'tags': ['blue', 'amber'], 'description': 'Users'}),
        ('panos_schedule', base + '/schedule/entry', 'Office'): (
            '<schedule-type><recurring><weekly>' + members('monday', '08:00-12:00', '13:00-17:00')
            + members('friday', '08:00-12:00') + '</weekly></recurring></schedule-type>',
            {'schedule_type': {'recurring': {'weekly': {'monday': ['08:00-12:00', '13:00-17:00'], 'friday': ['08:00-12:00']}}}}),
        ('panos_schedule', base + '/schedule/entry', 'Freeze'): (
            '<schedule-type>' + members('non-recurring', '2030/01/01@00:00-2030/01/02@00:00') + '</schedule-type>',
            {'schedule_type': {'non_recurring': ['2030/01/01@00:00-2030/01/02@00:00']}}),
        ('panos_external_dynamic_list', lists, 'Blocked'): (
            '<type><ip><url>https://lists.example.test/ip.txt</url><certificate-profile>None</certificate-profile>'
            + members('exception-list', '192.0.2.9') + '<recurring><five-minute/></recurring></ip></type>',
            {'type': {'ip': {'url': 'https://lists.example.test/ip.txt', 'certificate_profile': 'None',
                             'exception_list': ['192.0.2.9'], 'recurring': {'five_minute': {}}}}}),
        ('panos_external_dynamic_list', lists, 'Domains'): (
            '<type><domain><url>https://lists.example.test/dns.txt</url><certificate-profile>Lists</certificate-profile>'
            '<expand-domain>yes</expand-domain><recurring><daily><at>03</at></daily></recurring></domain></type>',
            {'type': {'domain': {'url': 'https://lists.example.test/dns.txt', 'certificate_profile': 'Lists',
                                 'expand_domain': True, 'recurring': {'daily': {'at': '03'}}}}}),
        ('panos_antivirus_security_profile', profiles + 'virus/entry', 'AV'): (
            '<decoder>' + entry('http', '<action>reset-both</action><wildfire-action>drop</wildfire-action><mlav-action>alert</mlav-action>')
            + entry('smb', '<action>default</action><wildfire-action>default</wildfire-action><mlav-action>default</mlav-action>')
            + '</decoder><application>' + entry('ssl', '<action>alert</action>') + '</application><threat-exception>'
            + entry('100001', '') + '</threat-exception><packet-capture>yes</packet-capture>',
            {'decoders': [{'name': 'http', 'action': 'reset-both', 'wildfire_action': 'drop', 'ml_action': 'alert'},
                          {'name': 'smb', 'action': 'default', 'wildfire_action': 'default', 'ml_action': 'default'}],
             'application_exceptions': [{'name': 'ssl', 'action': 'alert'}], 'threat_exceptions': [{'name': '100001'}],
             'packet_capture': True}),
        ('panos_anti_spyware_security_profile', profiles + 'spyware/entry', 'AS'): (
            '<botnet-domains><lists>' + entry('default-paloalto-dns', '<action><sinkhole/></action><packet-capture>single-packet</packet-capture>')
            + '</lists><sinkhole><ipv4-address>pan-sinkhole-default-ip</ipv4-address><ipv6-address>::1</ipv6-address></sinkhole>'
            '</botnet-domains><rules>'
            + entry('Critical', '<threat-name>any</threat-name><category>any</category><packet-capture>disable</packet-capture>'
                    + members('severity', 'critical', 'high') + '<action><block-ip><track-by>source</track-by><duration>300</duration></block-ip></action>')
            + entry('Rest', '<threat-name>any</threat-name><category>any</category><packet-capture>disable</packet-capture>'
                    + members('severity', 'any') + '<action><default/></action>') + '</rules>',
            {'botnet_domains': {
                'lists': [{'name': 'default-paloalto-dns', 'action': {'sinkhole': {}}, 'packet_capture': 'single-packet'}],
                'sinkhole': {'ipv4_address': 'pan-sinkhole-default-ip', 'ipv6_address': '::1'}},
             'rules': [{'name': 'Critical', 'threat_name': 'any', 'category': 'any', 'packet_capture': 'disable',
                        'severity': ['critical', 'high'], 'action': {'block_ip': {'track_by': 'source', 'duration': 300}}},
                       {'name': 'Rest', 'threat_name': 'any', 'category': 'any', 'packet_capture': 'disable',
                        'severity': ['any'], 'action': {'default': {}}}]}),
        ('panos_file_blocking_security_profile', profiles + 'file-blocking/entry', 'Files'): (
            '<rules>' + entry('Executables', members('application', 'any') + members('file-type', 'PE', 'dll')
                              + '<direction>both</direction><action>block</action>') + '</rules>',
            {'rules': [{'name': 'Executables', 'applications': ['any'], 'file_types': ['PE', 'dll'],
                        'direction': 'both', 'action': 'block'}]}),
    }
    source = '<certificate-profile>None</certificate-profile>'
    skipped = [
        (lists, entry('Login', f'<type><ip><url>https://lists.example.test/</url>{source}'
                      f'<auth><username>reader</username><password>{SECRET}</password></auth></ip></type>')),
        (lists, entry('Token', f'<type><url><url>https://lists.example.test/?token={SECRET}</url>{source}</url></type>')),
        (profiles + 'virus/entry', entry('default', '<decoder/>', ' loc="predefined"')),
        (profiles + 'custom-url-category/entry', entry('Override', '<type>URL List</type><disable-override>yes</disable-override>')),
    ]
    # Without these values the provider plans to add its schema default.
    incomplete = [
        (profiles + 'custom-url-category/entry', 'Untyped', members('list', 'old.example.test/')),
        (profiles + 'file-blocking/entry', 'NoAction', '<rules>' + entry('Rule', members('file-type', 'any')) + '</rules>'),
    ]
    return objects, skipped, incomplete


def case(provider):
    objects, skipped, incomplete = policy_objects(VSYS)
    return build(provider, ['--vsys=vsys2', '--resources=applications,custom_url_categories,dynamic_user_groups,schedules,'
                            'external_dynamic_lists,antivirus_profiles,anti_spyware_profiles,file_blocking_profiles'],
                 'PA-VM', LOCATION, objects, skipped, incomplete)
