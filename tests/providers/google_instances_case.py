# SPDX-License-Identifier: Apache-2.0
"""Discover VMs by zone, skip managed GKE nodes and refresh boot disks."""
from google_case import COMPUTE, COMPUTE_ROOT, PROJECT, REGION, SELF, ZONES, adc_case


def case(key):
    discovery = {}
    reads = {}
    ids = []
    for index, zone in enumerate(ZONES):
        name = f'fixture-vm-{index}'
        root = f'{COMPUTE_ROOT}/zones/{zone}'
        zone_link = f'{SELF}/zones/{zone}'
        disk = {
            'kind': 'compute#disk', 'id': str(1234567890123456790 + index), 'name': name,
            'zone': zone_link, 'selfLink': f'{zone_link}/disks/{name}',
            'status': 'READY', 'sizeGb': '20', 'type': f'{zone_link}/diskTypes/pd-balanced',
            'sourceImage': 'https://www.googleapis.com/compute/v1/projects/debian-cloud/global/images/debian-12-bookworm-v20250610',
        }
        vm = {
            'kind': 'compute#instance', 'id': str(1234567890123456800 + index), 'name': name,
            'zone': zone_link, 'selfLink': f'{zone_link}/instances/{name}', 'status': 'RUNNING',
            'machineType': f'{zone_link}/machineTypes/e2-medium', 'deletionProtection': False,
            'disks': [{'boot': True, 'type': 'PERSISTENT', 'mode': 'READ_WRITE', 'autoDelete': True,
                       'deviceName': name, 'source': disk['selfLink'], 'interface': 'SCSI', 'index': 0}],
            'networkInterfaces': [{
                'name': 'nic0', 'network': f'{SELF}/global/networks/fixture-regional',
                'subnetwork': f'{SELF}/regions/{REGION}/subnetworks/fixture-apps',
                'networkIP': f'10.32.0.{10 + index}', 'stackType': 'IPV4_ONLY',
            }],
            'scheduling': {'automaticRestart': True, 'onHostMaintenance': 'MIGRATE',
                           'preemptible': False, 'provisioningModel': 'STANDARD'},
        }
        listing = {'kind': 'compute#instanceList', 'items': [vm]}
        if index == 0:
            first = {'kind': 'compute#instanceList', 'items': [{'name': 'gke-fixture-pool-0001'}],
                     'nextPageToken': 'more-vms'}

            def page(query, second=listing):
                if 'pageToken' not in query:
                    return first
                if query['pageToken'] == ['more-vms']:
                    return second
                return None

            discovery[COMPUTE, f'{root}/instances'] = page
        else:
            discovery[COMPUTE, f'{root}/instances'] = listing
        reads[COMPUTE, f'{root}/instances/{name}'] = vm
        reads[COMPUTE, f'{root}/disks/{name}'] = disk
        # v8.12 Read sets a full zonal ID even though Terraformer seeded only the VM name.
        ids.append(f'projects/{PROJECT}/zones/{zone}/instances/{name}')

    return adc_case(key, 'instances', region=REGION, discovery=discovery, reads=reads,
                    expected={'google_compute_instance': ids})
