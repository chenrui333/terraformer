# SPDX-License-Identifier: Apache-2.0
"""Regional Compute inventories use the selected region, not global endpoints."""
from google_case import COMPUTE, COMPUTE_ROOT, REGION, SELF, adc_case


def case(key):
    root = f'{COMPUTE_ROOT}/regions/{REGION}'
    region = f'{SELF}/regions/{REGION}'
    subnet = {
        'kind': 'compute#subnetwork', 'id': '1234567890123456781', 'name': 'fixture-apps',
        'region': region, 'selfLink': f'{region}/subnetworks/fixture-apps',
        'network': f'{SELF}/global/networks/fixture-regional', 'ipCidrRange': '10.32.0.0/24',
        'gatewayAddress': '10.32.0.1', 'privateIpGoogleAccess': True, 'stackType': 'IPV4_ONLY',
        'purpose': 'PRIVATE', 'state': 'READY',
        'secondaryIpRanges': [{'rangeName': 'pods', 'ipCidrRange': '10.40.0.0/16'}],
    }
    address = {
        'kind': 'compute#address', 'id': '1234567890123456782', 'name': 'fixture-reserved',
        'region': region, 'selfLink': f'{region}/addresses/fixture-reserved', 'status': 'RESERVED',
        'addressType': 'INTERNAL', 'address': '10.32.0.42', 'subnetwork': subnet['selfLink'],
        'purpose': 'GCE_ENDPOINT', 'ipVersion': 'IPV4',
    }
    def check_hcl(files):
        # The provider computes these when omitted, so the plan cannot show the loss.
        text = ''.join(files.values())
        for value in ('10.32.0.42', '10.40.0.0/16', 'pods'):
            if f'"{value}"' not in text:
                raise RuntimeError(f'lost regional configuration: {value}')

    fixture = adc_case(
        key, 'addresses,subnetworks', region=REGION,
        discovery={
            (COMPUTE, f'{root}/addresses'): {'kind': 'compute#addressList', 'items': [address]},
            (COMPUTE, f'{root}/subnetworks'): {'kind': 'compute#subnetworkList', 'items': [subnet]},
        },
        reads={(COMPUTE, f'{root}/addresses/fixture-reserved'): address,
               (COMPUTE, f'{root}/subnetworks/fixture-apps'): subnet},
        expected={'google_compute_address': ['fixture-reserved'], 'google_compute_subnetwork': ['fixture-apps']},
    )
    fixture['check_hcl'] = check_hcl
    return fixture
