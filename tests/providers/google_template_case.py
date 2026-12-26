# SPDX-License-Identifier: Apache-2.0
"""An instance template with an untagged network interface."""
from google_case import COMPUTE, COMPUTE_ROOT, SELF, adc_case


def case(key):
    path = f'{COMPUTE_ROOT}/global/instanceTemplates'
    template = {
        'kind': 'compute#instanceTemplate', 'id': '7567890123456789001', 'name': 'web-v1', 'description': 'Web workers',
        'creationTimestamp': '2025-01-01T00:00:00.000-08:00', 'selfLink': f'{SELF}/global/instanceTemplates/web-v1', 'properties': {
            'machineType': 'e2-medium', 'canIpForward': False, 'tags': {'items': ['web']}, 'metadata': {'kind': 'compute#metadata'},
            'networkInterfaces': [{'kind': 'compute#networkInterface', 'name': 'nic0', 'network': f'{SELF}/global/networks/main'}],
            'disks': [{'kind': 'compute#attachedDisk', 'type': 'PERSISTENT', 'mode': 'READ_WRITE', 'boot': True, 'autoDelete': True,
                       'deviceName': 'boot', 'index': 0, 'interface': 'SCSI', 'initializeParams': {
                           'sourceImage': 'projects/debian-cloud/global/images/family/debian-12', 'diskSizeGb': '20',
                           'diskType': 'pd-balanced'}}],
            'scheduling': {'onHostMaintenance': 'MIGRATE', 'automaticRestart': True, 'preemptible': False,
                           'provisioningModel': 'STANDARD'}}}
    fixture = adc_case(key, 'instanceTemplates', discovery={(COMPUTE, path): {'items': [template]}},
                       reads={(COMPUTE, f'{path}/web-v1'): template}, lookups={(COMPUTE, f'{path}/{template["id"]}'): template},
                       expected={'google_compute_instance_template': ['web-v1']})
    fixture['identity'] = lambda kind, attrs: attrs['name']
    # A plan reads the template by the unique ID in its state.
    fixture['request_name'] = lambda host, requested, query: requested.replace(template['id'], 'web-v1')
    return fixture
