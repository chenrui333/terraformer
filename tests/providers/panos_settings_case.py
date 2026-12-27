# SPDX-License-Identifier: Apache-2.0
"""General settings of a firewall in the default v1 mode, with an NTP key that no output may contain."""
from panos_xml import DEVICE, HOST, KEY, MISSING, operation


NTP_KEY = 'fixture-encrypted-ntp-key'
SYSTEM = DEVICE + '/deviceconfig/system'
TELEMETRY = SYSTEM + '/update-schedule/statistics-service'
VSYS = DEVICE + '/vsys/entry/@name'
PROFILES = [f'/config/shared/log-settings/{kind}/entry/@name' for kind in ('email', 'http', 'snmptrap', 'syslog')]


def settings_case(key, proxy, expected):
    ntp = ('<ntp-servers><primary-ntp-server><ntp-server-address>192.0.2.123</ntp-server-address><authentication-type>'
           f'<symmetric-key><key-id>7</key-id><algorithm><sha1><authentication-key>{NTP_KEY}</authentication-key></sha1></algorithm>'
           '</symmetric-key></authentication-type></primary-ntp-server></ntp-servers>')
    system = ('<hostname>edge</hostname><ip-address>192.0.2.10</ip-address><timezone>UTC</timezone><domain>example.test</domain>'
              '<update-server>updates.paloaltonetworks.com</update-server><server-verification>yes</server-verification>'
              f'{proxy}<dns-setting><servers><primary>192.0.2.53</primary></servers></dns-setting>{ntp}')
    replies = {
        SYSTEM: f'<system>{system}</system>',
        TELEMETRY: '<statistics-service><application-reports>yes</application-reports><url-reports>no</url-reports></statistics-service>',
        VSYS: '<entry name="vsys1"/>',
    }

    def route(method, host, path, query, headers, body):
        xpath = operation(path, body)
        if method != 'POST' or host != HOST or KEY not in (headers.get('X-PAN-KEY'), body.decode().partition('key=')[2].partition('&')[0]):
            return None
        if b'type=op' in body:
            data = '<system><model>PA-VM</model><sw-version>11.1.0</sw-version></system>'
        elif xpath in PROFILES:
            return 200, MISSING, {'Content-Type': 'text/xml'}
        elif xpath in replies:
            data = replies[xpath]
        else:
            return None
        return 200, f'<response status="success" code="19"><result>{data}</result></response>', {'Content-Type': 'text/xml'}

    return {
        'hosts': [HOST], 'env': {'PANOS_HOSTNAME': HOST, 'PANOS_API_KEY': KEY}, 'sensitive': [KEY, NTP_KEY],
        'args': [key, '--resources=firewall_device_config', '--vsys=vsys1'],
        'operation': operation, 'route': route,
        # The command checks the virtual system before the import starts, so its report cannot contain a refusal of that.
        'discovery': [SYSTEM, *PROFILES], 'reads': [SYSTEM, TELEMETRY],
        'expected': expected,
    }


def case(key):
    return settings_case(key, '', {'panos_general_settings': ['edge'], 'panos_telemetry': ['192.0.2.10']})
