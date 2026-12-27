# SPDX-License-Identifier: Apache-2.0
"""A Kubernetes cluster whose read returns a kubeconfig."""
from base64 import b64encode


def case(key):
    token = 'fixture-digitalocean-token-only'
    api = 'api.digitalocean.com'
    cluster_id = 'bd5f5959-5e1e-4205-a714-a914373942af'
    cluster_token = 'synthetic-cluster-token'
    created = '2025-01-01T00:00:00Z'
    pool = dict(id='cdda885e-7663-40c8-bc74-3a036c66545d', name='default', size='s-1vcpu-2gb', count=1, auto_scale=False, min_nodes=0, max_nodes=0,
                tags=['k8s', f'k8s:{cluster_id}', 'k8s:worker', 'terraform:default-node-pool'], labels={}, taints=[],
                nodes=[dict(id='478247f8-b1bb-4f7a-8db9-2a5f8d4b8f8f', name='default-1', status={'state': 'running'}, droplet_id='205545370',
                            created_at=created, updated_at=created)])
    cluster = dict(id=cluster_id, name='fixture', region='nyc3', version='1.34.1-do.0', cluster_subnet='10.244.0.0/16',
                   service_subnet='10.245.0.0/16', vpc_uuid='c33931f2-a26a-4e61-b85c-4e95a2ec431b', ipv4='192.0.2.10',
                   endpoint=f'https://{cluster_id}.k8s.example.test', tags=['k8s', f'k8s:{cluster_id}', 'fixture'], node_pools=[pool],
                   status={'state': 'running'}, created_at=created, updated_at=created, auto_upgrade=False, surge_upgrade=False, ha=False, max_pods_per_node=110,
                   maintenance_policy={'start_time': '04:00', 'duration': '4h0m0s', 'day': 'any'})
    base = '/v2/kubernetes/clusters'
    detail = f'{base}/{cluster_id}'
    credentials = f'{detail}/credentials'

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != 'Bearer ' + token:
            return 401, {'message': 'unauthorized'}
        if path == base:
            return 200, {'kubernetes_clusters': [cluster], 'links': {}, 'meta': {'total': 1}}
        if path == detail:
            return 200, {'kubernetes_cluster': cluster}
        if path == credentials:
            return 200, {'server': cluster['endpoint'], 'certificate_authority_data': b64encode(b'fixture CA').decode(),
                         'token': cluster_token, 'expires_at': '2099-01-01T00:00:00Z'}
        return None

    return dict(args=[key, '--resources=kubernetes_cluster'], hosts=[api], env={'DIGITALOCEAN_TOKEN': token},
                sensitive=[token, cluster_token], route=route, discovery=[base], reads=[detail, credentials],
                expected={'digitalocean_kubernetes_cluster': [cluster_id]})
