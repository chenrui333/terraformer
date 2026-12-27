# SPDX-License-Identifier: Apache-2.0
"""GKE v1beta1 discovery, v1 cluster and node pool reads, and Compute pool sizing."""
from base64 import b64encode

from google_case import COMPUTE, COMPUTE_ROOT, PROJECT, REGION, SELF, ZONES, adc_case


def case(key):
    host = 'container.googleapis.com'
    zone = ZONES[0]
    name = 'fixture-cluster'
    location = f'projects/{PROJECT}/locations'
    cluster_path = f'/v1/{location}/{zone}/clusters/{name}'
    manager = 'gke-fixture-cluster-workers-01234567-grp'
    manager_link = f'{SELF}/zones/{zone}/instanceGroupManagers/{manager}'
    version = '1.35.2-gke.1000000'
    client_key = b64encode(b'synthetic GKE client key').decode()
    pool = {
        'name': 'workers', 'locations': [zone], 'initialNodeCount': 2, 'version': version,
        'selfLink': f'https://{host}{cluster_path}/nodePools/workers', 'status': 'RUNNING',
        'instanceGroupUrls': [manager_link], 'management': {'autoRepair': True, 'autoUpgrade': True},
        'config': {
            'machineType': 'e2-standard-2', 'diskSizeGb': 100, 'diskType': 'pd-balanced',
            'imageType': 'COS_CONTAINERD', 'serviceAccount': 'default',
            'oauthScopes': ['https://www.googleapis.com/auth/logging.write'],
            'metadata': {'disable-legacy-endpoints': 'true'},
        },
    }
    cluster = {
        'name': name, 'location': zone, 'zone': zone, 'locations': [zone], 'status': 'RUNNING',
        'selfLink': f'https://{host}{cluster_path}', 'endpoint': '192.0.2.20',
        'currentMasterVersion': version, 'currentNodeVersion': version,
        'releaseChannel': {'channel': 'REGULAR'}, 'legacyAbac': {'enabled': False},
        'initialNodeCount': 2, 'nodePools': [pool], 'shieldedNodes': {'enabled': True},
        'loggingService': 'logging.googleapis.com/kubernetes',
        'monitoringService': 'monitoring.googleapis.com/kubernetes',
        'autoscaling': {'enableNodeAutoprovisioning': False, 'autoscalingProfile': 'BALANCED'},
        'masterAuth': {'clientCertificateConfig': {'issueClientCertificate': True}, 'clientKey': client_key,
                       **dict.fromkeys(('clientCertificate', 'clusterCaCertificate'), b64encode(b'fixture certificate').decode())},
        'networkConfig': {
            'network': f'projects/{PROJECT}/global/networks/fixture-regional',
            'subnetwork': f'projects/{PROJECT}/regions/{REGION}/subnetworks/fixture-apps',
            'datapathProvider': 'LEGACY_DATAPATH',
        },
        'clusterIpv4Cidr': '10.48.0.0/14', 'servicesIpv4Cidr': '10.51.240.0/20',
    }
    composer = {'name': 'fixture-composer', 'location': zone,
                'resourceLabels': {'goog-composer-environment': 'fixture-managed'}}
    # The provider refreshes a pool from its parent's list and resolves size through
    # zonal instanceGroupManagers.list, not an individual pool or manager GET.
    fixture = adc_case(
        key, 'gke', discovery={(host, f'/v1beta1/{location}/-/clusters'): {'clusters': [composer, cluster]}},
        reads={
            (host, cluster_path): cluster,
            (host, f'{cluster_path}/nodePools'): {'nodePools': [pool]},
            (COMPUTE, f'{COMPUTE_ROOT}/zones/{zone}/instanceGroupManagers'): {
                'kind': 'compute#instanceGroupManagerList',
                'items': [{'name': manager, 'selfLink': manager_link, 'targetSize': 2,
                           'instanceGroup': f'{SELF}/zones/{zone}/instanceGroups/{manager}'}],
            },
        },
        expected={'google_container_cluster': [name], 'google_container_node_pool': [f'{zone}/{name}/workers']},
    )
    fixture['sensitive'].append(client_key)
    return fixture
