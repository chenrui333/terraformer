# SPDX-License-Identifier: Apache-2.0
"""PAN-OS v2 wildcard on a firewall that uses only one object category."""
import panos_v2_case as base
from panos_v2_objects_case import policy_objects


VSYS = "/config/devices/entry[@name='localhost.localdomain']/vsys/entry/@name"
EMPTY = [base.GROUP_PATH, base.ZONE_PATH + '/@name', *(path for path in base.OBJECTS if path != base.TAG_PATH),
         *sorted({path for _, path, _ in policy_objects(base.ROOT)[0]})]


def route(method, host, path, query, headers, body):
    xpath = base.operation(path, body)
    # A device reports a category without objects as a missing node. Only the
    # list of virtual systems tells it apart from a mistyped location.
    if xpath in EMPTY:
        return 200, '<response status="success" code="7"><result/></response>', {'Content-Type': 'text/xml'}
    names = {VSYS: ('vsys1', 'vsys2'), base.PATH + '/@name': base.ADDRESSES}.get(xpath)
    if names is not None:
        data = ''.join(f'<entry name="{name}"/>' for name in names)
        return 200, (f'<response status="success" code="19"><result total-count="{len(names)}" count="{len(names)}">'
                     f'{data}</result></response>'), {'Content-Type': 'text/xml'}
    return base.route(method, host, path, query, headers, body)


def case(provider):
    return {
        'hosts': [base.HOST], 'env': {'PANOS_HOSTNAME': base.HOST, 'PANOS_API_KEY': base.KEY}, 'sensitive': [base.KEY],
        'args': [provider, '--panos-v2', '--resources=*', '--vsys=vsys2'],
        'operation': base.operation, 'route': route, 'identity': base.identity,
        'discovery': [base.PATH + '/@name', base.TAG_PATH, VSYS, *EMPTY],
        'reads': [f"{path}[@name='{name}']" for path, names in ((base.PATH, base.ADDRESSES), (base.TAG_PATH, ('blue', 'amber')))
                  for name in names],
        'expected': {'panos_address': ['vsys2/Web-01', 'vsys2/Web_01'],
                     'panos_administrative_tag': ['vsys2/amber', 'vsys2/blue']},
    }
