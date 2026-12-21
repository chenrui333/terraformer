# SPDX-License-Identifier: Apache-2.0
"""PAN-OS XML config discovery and independent v2 provider reads."""
from urllib.parse import parse_qs


HOST = 'firewall.example.test'
KEY = 'panos-local-fixture-key'
ROOT = "/config/devices/entry[@name='localhost.localdomain']/vsys/entry[@name='vsys2']"
PATH = ROOT + '/address/entry'
GROUP_PATH = ROOT + '/address-group/entry'
GROUP = ('<entry name="Servers"><static><member>Web_01</member><member>Web-01</member></static>'
         '<description>Web tier</description><tag><member>blue</member></tag></entry>')
ADDRESSES = {'Web-01': '<ip-netmask>192.0.2.1/32</ip-netmask>', 'Web_01': '<fqdn>web.example.test</fqdn>'}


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
    elif xpath == GROUP_PATH:
        data = GROUP + '<entry name="Dynamic"><dynamic><filter>blue</filter></dynamic></entry>'
    elif xpath == GROUP_PATH + "[@name='Servers']":
        data = GROUP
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
    if 'id' in attrs or location != {'vsys': {'ngfw_device': 'localhost.localdomain', 'name': 'vsys2'}}:
        raise RuntimeError(f'unexpected {kind} location or synthetic id')
    if kind == 'panos_address_group' and (attrs['static'] != ['Web_01', 'Web-01'] or attrs.get('dynamic') is not None
                                         or attrs['tag'] != ['blue'] or attrs['description'] != 'Web tier'):
        raise RuntimeError('incorrect static address group configuration')
    return 'vsys2/' + attrs['name']


def case(provider):
    return {
        'hosts': [HOST], 'env': {'PANOS_HOSTNAME': HOST, 'PANOS_API_KEY': KEY}, 'sensitive': [KEY],
        'args': [provider, '--panos-v2', '--resources=addresses,address_groups', '--vsys=vsys2',
                 '--filter=Type=address;Name=name;Value=Web-01:Web_01',
                 '--filter=Type=address_group;Name=name;Value=Servers:Dynamic'],
        'operation': operation, 'route': route, 'identity': identity,
        'discovery': [PATH + '/@name', GROUP_PATH],
        'reads': [f"{PATH}[@name='{name}']" for name in ADDRESSES] + [GROUP_PATH + "[@name='Servers']"],
        'expected': {'panos_address': ['vsys2/Web-01', 'vsys2/Web_01'], 'panos_address_group': ['vsys2/Servers']},
    }
