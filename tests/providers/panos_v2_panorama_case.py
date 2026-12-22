# SPDX-License-Identifier: Apache-2.0
"""PAN-OS v2 profiles that the provider can only address on Panorama."""
from panos_v2_objects_case import policy_objects
from panos_xml import DEVICE, MISSING, SECRET, build, entry, members


GROUP = DEVICE + "/device-group/entry[@name='branch']"
LOCATION = {'device_group': {'name': 'branch', 'panorama_device': 'localhost.localdomain'}}
PROFILES = GROUP + '/profiles/'
GROUPS = GROUP + '/profile-group/entry'
LOGS = GROUP + '/log-settings/profiles/entry'
RULE = ('<threat-name>any</threat-name><category>any</category><host>server</host><packet-capture>disable</packet-capture>'
        + members('cve', 'any') + members('vendor-id', 'any') + members('severity', 'critical'))
OBJECTS = {
    ('panos_vulnerability_security_profile', PROFILES + 'vulnerability/entry', 'VP'): (
        '<rules>' + entry('Servers', RULE + '<action><reset-both/></action>') + '</rules><threat-exception>'
        + entry('30003', '<packet-capture>disable</packet-capture><action><alert/></action><exempt-ip>' + entry('192.0.2.7', '')
                + '</exempt-ip><time-attribute><interval>60</interval><threshold>5</threshold><track-by>source</track-by></time-attribute>')
        + '</threat-exception>',
        {'rules': [{'name': 'Servers', 'threat_name': 'any', 'category': 'any', 'host': 'server', 'packet_capture': 'disable',
                    'cve': ['any'], 'vendor_id': ['any'], 'severity': ['critical'], 'action': {'reset_both': {}}}],
         'threat_exception': [{'name': '30003', 'packet_capture': 'disable', 'action': {'alert': {}},
                               'exempt_ip': [{'name': '192.0.2.7'}],
                               'time_attribute': {'interval': 60, 'threshold': 5, 'track_by': 'source'}}]}),
    ('panos_url_filtering_security_profile', PROFILES + 'url-filtering/entry', 'Web'): (
        members('block', 'malware', 'phishing') + members('alert', 'Partners')
        + '<credential-enforcement><mode><ip-user/></mode><log-severity>medium</log-severity>' + members('block', 'malware')
        + '</credential-enforcement><log-http-hdr-xff>yes</log-http-hdr-xff><safe-search-enforcement>no</safe-search-enforcement>',
        {'block': ['malware', 'phishing'], 'alert': ['Partners'],
         'credential_enforcement': {'mode': {'ip_user': {}}, 'log_severity': 'medium', 'block': ['malware']},
         'log_http_hdr_xff': True, 'safe_search_enforcement': False}),
    ('panos_wildfire_analysis_security_profile', PROFILES + 'wildfire-analysis/entry', 'WF'): (
        '<rules>' + entry('All', members('application', 'any') + members('file-type', 'any')
                          + '<direction>both</direction><analysis>public-cloud</analysis>') + '</rules>',
        {'rules': [{'name': 'All', 'application': ['any'], 'file_type': ['any'], 'direction': 'both',
                    'analysis': 'public-cloud'}]}),
    ('panos_security_profile_group', GROUPS, 'Strict'): (
        members('virus', 'AV') + members('spyware', 'AS') + members('vulnerability', 'VP') + members('url-filtering', 'Web')
        + members('file-blocking', 'Files') + members('wildfire-analysis', 'WF') + '<disable-override>no</disable-override>',
        {'virus': ['AV'], 'spyware': ['AS'], 'vulnerability': ['VP'], 'url_filtering': ['Web'], 'file_blocking': ['Files'],
         'wildfire_analysis': ['WF'], 'disable_override': 'no'}),
    ('panos_log_forwarding_profile', LOGS, 'Central'): (
        '<enhanced-application-logging>yes</enhanced-application-logging><match-list>'
        + entry('Threats', '<log-type>threat</log-type><filter>(severity geq high)</filter><send-to-panorama>yes</send-to-panorama>'
                '<quarantine>no</quarantine>' + members('send-syslog', 'SIEM') + '<actions>'
                + entry('Tag', '<type><tagging><target>source-address</target><action>add-tag</action><timeout>30</timeout>'
                        '<registration><localhost/></registration>' + members('tags', 'risky') + '</tagging></type>') + '</actions>')
        + '</match-list>',
        {'enhanced_application_logging': True, 'match_list': [
            {'name': 'Threats', 'log_type': 'threat', 'filter': '(severity geq high)', 'send_to_panorama': True,
             'quarantine': False, 'send_syslog': ['SIEM'], 'actions': [
                 {'name': 'Tag', 'type': {'tagging': {'target': 'source-address', 'action': 'add-tag', 'timeout': 30,
                                                      'registration': {'localhost': {}}, 'tags': ['risky']}}}]}]}),
}
SKIPPED = [
    (GROUPS, entry('Parent', members('virus', 'AV'), ' loc="shared"')),
    (PROFILES + 'vulnerability/entry', entry('strict', '', ' loc="predefined"')),
    (PROFILES + 'url-filtering/entry', entry('Headers', '<http-header-insertion>' + entry(
        'Tenant', '<type>' + entry('Custom', '<headers>' + entry('h1', f'<header>X-Token</header><value>{SECRET}</value>')
                                   + '</headers>') + '</type>') + '</http-header-insertion>')),
]


def case(provider):
    objects, skipped, incomplete = policy_objects(GROUP)
    # The kinds that panos_v2_case covers are unused in this device group.
    unused = ('address/entry/@name', 'address-group/entry', 'application-group/entry', 'service/entry',
              'service-group/entry', 'tag/entry')
    lists = {DEVICE + '/device-group/entry/@name': entry('branch', ''), **{f'{GROUP}/{path}': MISSING for path in unused}}
    return build(provider, ['--device-group=branch', '--resources=*'], 'Panorama', LOCATION, {**objects, **OBJECTS},
                 skipped + SKIPPED, incomplete, lists)
