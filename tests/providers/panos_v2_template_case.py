# SPDX-License-Identifier: Apache-2.0
"""PAN-OS v2 network configuration in a Panorama template."""
from panos_v2_network_case import network
from panos_xml import DEVICE, MISSING, build, entry, members


TEMPLATE = DEVICE + "/template/entry[@name='edge']" + DEVICE
SYSTEMS = TEMPLATE + '/vsys/entry'
BASE = {'name': 'edge', 'panorama_device': 'localhost.localdomain', 'ngfw_device': 'localhost.localdomain'}
# The provider stores the importing vsys of these types. An empty name means
# that no vsys imports the interface.
IMPORTED = {
    'panos_ethernet_interface': {'ethernet1/1': 'vsys1', 'ethernet1/4': 'vsys2'},
    'panos_aggregate_interface': {},
    'panos_loopback_interface': {'loopback.10': 'vsys1'},
    'panos_tunnel_interface': {'tunnel.5': 'vsys2'},
    'panos_virtual_router': {'Core': 'vsys1'},
}


def case(provider):
    objects, skipped, incomplete = network(TEMPLATE)
    located = {}
    for (kind, path, name), (xml, attributes) in objects.items():
        vsys = {'vsys': IMPORTED[kind].get(name, '')} if kind in IMPORTED else {}
        located[kind, path, name] = xml, {**attributes, 'location': {'template': {**BASE, **vsys}}}
    imports = "[@name='{}']/import/network/{}"
    lists = {
        SYSTEMS + '/@name': entry('vsys1', '') + entry('vsys2', ''),
        SYSTEMS + imports.format('vsys1', 'interface'): members('interface', 'ethernet1/1', 'loopback.10'),
        SYSTEMS + imports.format('vsys2', 'interface'): members('interface', 'ethernet1/4', 'tunnel.5'),
        SYSTEMS + imports.format('vsys1', 'virtual-router'): members('virtual-router', 'Core'),
        SYSTEMS + imports.format('vsys2', 'virtual-router'): MISSING,
    }
    return build(provider, ['--template=edge', '--resources=*'], 'Panorama', None, located, skipped, incomplete, lists)
