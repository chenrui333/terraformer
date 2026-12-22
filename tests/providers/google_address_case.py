# SPDX-License-Identifier: Apache-2.0
from google_case import COMPUTE, COMPUTE_ROOT, SELF, adc_case


def case(key):
    collection = f'{COMPUTE_ROOT}/global/addresses'
    name = 'frontend-ip'
    address = {'kind': 'compute#address', 'name': name, 'id': '1234567890123456789',
               'address': '192.0.2.1', 'addressType': 'EXTERNAL', 'ipVersion': 'IPV4',
               'status': 'RESERVED', 'selfLink': f'{SELF}/global/addresses/{name}'}
    def check_hcl(files):
        # The provider computes an omitted address, so the plan cannot show the loss.
        if '"192.0.2.1"' not in ''.join(files.values()):
            raise RuntimeError('lost the reserved global address')

    fixture = adc_case(key, 'globalAddresses',
                       discovery={(COMPUTE, collection): {'kind': 'compute#addressList', 'items': [address]}},
                       reads={(COMPUTE, f'{collection}/{name}'): address},
                       expected={'google_compute_global_address': [name]})
    fixture['check_hcl'] = check_hcl
    return fixture
