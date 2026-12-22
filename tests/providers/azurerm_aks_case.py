# SPDX-License-Identifier: Apache-2.0
"""AKS VMSS user pool with subnet, autoscaler, zones and rolling upgrade policy."""
from azurerm_case import BASE, GROUP_ID, GROUP_LIST, arm_case, managed
from azurerm_identity_case import ISSUER


def case(key):
    version = '2026-07-01'
    collection = '/providers/Microsoft.ContainerService/managedClusters'
    cluster_id = GROUP_ID + collection + '/fixture-aks'
    subnet_id = GROUP_ID + '/providers/Microsoft.Network/virtualNetworks/fixture-vnet/subnets/apps'
    cluster = {'name': 'fixture-aks', 'id': cluster_id, 'location': 'eastus',
               'type': 'Microsoft.ContainerService/managedClusters', 'properties': {
                   'provisioningState': 'Succeeded', 'oidcIssuerProfile': {'enabled': True, 'issuerURL': ISSUER},
                   'securityProfile': {'workloadIdentity': {'enabled': True}},
                   'networkProfile': {'networkPlugin': 'azure', 'networkPluginMode': 'overlay'}}}
    failed = dict(cluster, id=cluster_id + '-bad', name='fixture-aks-bad', properties={'provisioningState': 'Failed'})
    pools = cluster_id + '/agentPools'
    pool_id = pools + '/orders'
    props = {'provisioningState': 'Succeeded', 'mode': 'User', 'type': 'VirtualMachineScaleSets',
             'osType': 'Linux', 'osSKU': 'Ubuntu', 'vmSize': 'Standard_D4s_v5', 'count': 3, 'maxPods': 100,
             'enableAutoScaling': True, 'minCount': 2, 'maxCount': 8, 'availabilityZones': ['1', '2', '3'],
             'vnetSubnetID': subnet_id, 'osDiskSizeGB': 128, 'osDiskType': 'Managed', 'kubeletDiskType': 'OS',
             'orchestratorVersion': '1.35.3', 'nodeLabels': {'team': 'orders'}, 'nodeTaints': ['team=orders:NoSchedule'],
             'upgradeSettings': {'maxSurge': '33%', 'drainTimeoutInMinutes': 30, 'nodeSoakDurationInMinutes': 5}}
    pool = {'id': pool_id, 'name': 'orders', 'type': cluster['type'] + '/agentPools', 'properties': props}
    system = dict(pool, id=pools + '/system', name='system', properties=dict(props, mode='System'))
    canceled = dict(pool, id=pools + '/old', name='old', properties=dict(props, provisioningState='Canceled'))
    # AKS can list pools under lowercase segments that AzureRM cannot parse.
    listed = dict(pool, id=pool_id.replace('/resourceGroups/', '/resourcegroups/'))
    result = arm_case(
        ['--resources=aks'],
        {BASE + collection: (version, [failed], [managed(cluster), cluster]), **GROUP_LIST, pools: (version, [system, canceled], [listed])},
        version, [pool], {'azurerm_kubernetes_cluster_node_pool': [pool_id]},
    )

    def verify(kind, attrs):
        if attrs['kubernetes_cluster_id'] != cluster_id or attrs['vnet_subnet_id'] != subnet_id:
            raise RuntimeError('pool cluster or subnet was lost')
        return attrs['id']

    result['identity'] = verify
    return result
