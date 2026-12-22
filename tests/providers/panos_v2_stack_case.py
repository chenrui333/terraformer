# SPDX-License-Identifier: Apache-2.0
"""PAN-OS v2 network configuration in a Panorama template stack."""
from panos_v2_network_case import network
from panos_xml import DEVICE, build


STACK = DEVICE + "/template-stack/entry[@name='branches']" + DEVICE
LOCATION = {'template_stack': {'name': 'branches', 'panorama_device': 'localhost.localdomain',
                               'ngfw_device': 'localhost.localdomain'}}


def case(provider):
    objects, skipped, incomplete = network(STACK)
    return build(provider, ['--template-stack=branches', '--resources=*'], 'Panorama', LOCATION, objects, skipped, incomplete)
