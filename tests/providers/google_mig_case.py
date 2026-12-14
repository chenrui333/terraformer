# SPDX-License-Identifier: Apache-2.0
"""Regional managed instance groups are refreshed by manager, not backing group."""
from google_case import COMPUTE, COMPUTE_ROOT, REGION, SELF, ZONES, adc_case


def case(key):
    collection = f'{COMPUTE_ROOT}/regions/{REGION}/instanceGroupManagers'
    region = f'{SELF}/regions/{REGION}'
    name = 'fixture-workers'
    template = f'{SELF}/global/instanceTemplates/fixture-worker-v1'
    manager = {
        'kind': 'compute#instanceGroupManager', 'id': '1234567890123456783', 'name': name,
        'selfLink': f'{region}/instanceGroupManagers/{name}', 'region': region,
        'instanceGroup': f'{region}/instanceGroups/{name}', 'baseInstanceName': 'worker',
        'instanceTemplate': template, 'versions': [{'name': 'stable', 'instanceTemplate': template}],
        'targetSize': 2, 'listManagedInstancesResults': 'PAGELESS',
        'distributionPolicy': {'targetShape': 'EVEN', 'zones': [{'zone': f'{SELF}/zones/{z}'} for z in ZONES]},
        'namedPorts': [{'name': 'https', 'port': 443}], 'status': {'isStable': True},
    }
    return adc_case(
        key, 'regionInstanceGroupManagers', region=REGION,
        discovery={(COMPUTE, collection): {'kind': 'compute#regionInstanceGroupManagerList', 'items': [manager]}},
        reads={(COMPUTE, f'{collection}/{name}'): manager},
        # The provider's direct Read retains the seed; only its importer constructs a full path.
        expected={'google_compute_region_instance_group_manager': [name]},
    )
