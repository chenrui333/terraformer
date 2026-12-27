# SPDX-License-Identifier: Apache-2.0
"""A load balancer without sticky sessions."""


def case(key):
    token = 'fixture-digitalocean-token-only'
    api = 'api.digitalocean.com'
    base = '/v2/load_balancers'
    balancer = {
        'id': '4de7ac8b-495b-4884-9a69-1050c6793cd6', 'name': 'web', 'ip': '192.0.2.10', 'size_unit': 1, 'type': 'REGIONAL',
        'algorithm': 'round_robin', 'status': 'active', 'created_at': '2025-01-01T00:00:00Z',
        'forwarding_rules': [{'entry_protocol': 'http', 'entry_port': 80, 'target_protocol': 'http', 'target_port': 8080,
                              'certificate_id': '', 'tls_passthrough': False}],
        'health_check': {'protocol': 'http', 'port': 8080, 'path': '/ready', 'check_interval_seconds': 10,
                         'response_timeout_seconds': 5, 'healthy_threshold': 5, 'unhealthy_threshold': 3},
        'sticky_sessions': {'type': 'none'}, 'region': {'slug': 'nyc3', 'name': 'New York 3'}, 'droplet_ids': [], 'tag': 'web',
        'redirect_http_to_https': False, 'enable_proxy_protocol': False, 'enable_backend_keepalive': False,
        'vpc_uuid': 'a23a9bb5-174f-42a4-a0a7-fdbcbbee7491', 'project_id': '4e1bfbc3-dc3e-41f2-a18f-1b4d7ba71679',
        'http_idle_timeout_seconds': 60, 'disable_lets_encrypt_dns_records': False, 'network': 'EXTERNAL', 'network_stack': 'IPV4'}
    detail = f'{base}/{balancer["id"]}'

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != 'Bearer ' + token:
            return 401, {'message': 'unauthorized'}
        if path == base:
            return 200, {'load_balancers': [balancer], 'links': {}, 'meta': {'total': 1}}
        return (200, {'load_balancer': balancer}) if path == detail else None

    return dict(args=[key, '--resources=loadbalancer'], hosts=[api], env={'DIGITALOCEAN_TOKEN': token}, sensitive=[token],
                route=route, expected={'digitalocean_loadbalancer': [balancer['id']]}, discovery=[base], reads=[detail])
