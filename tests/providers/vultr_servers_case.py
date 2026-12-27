# SPDX-License-Identifier: Apache-2.0
"""Servers whose reads return a console URL with a token and the first password."""


def case(key):
    token = 'fixture-vultr-token-only'
    api = 'api.vultr.com'
    console, password = 'synthetic-console-token', 'synthetic-default-password'
    created = '2025-01-01T00:00:00+00:00'
    common = dict(main_ip='192.0.2.20', region='ewr', date_created=created, netmask_v4='255.255.255.0', gateway_v4='192.0.2.1',
                  status='active', os='Debian 13 x64 (trixie)', os_id=2625, app_id=0, image_id='', snapshot_id='', v6_network='', v6_main_ip='',
                  v6_network_size=0, label='web', tags=['fixture'], user_scheme='root', allowed_bandwidth=1000)
    server = dict(common, id='cb676a46-66fd-4dfb-b839-443f2e6c0b60', ram=1024, disk=25, vcpu_count=1, plan='vc2-1c-1gb', power_status='running',
                  server_status='ok', internal_ip='', kvm=f'https://console.example.test/?token={console}', firewall_group_id='', features=[],
                  hostname='web', vpc_only=False, default_password='')
    metal = dict(common, id='cb676a46-66fd-4dfb-b839-443f2e6c0b61', ram='32768 MB', disk='2x 240GB SSD', cpu_count=4, plan='vbm-4c-32gb',
                 default_password=password, mac_address=2199756823533, power_status='running', rescue_mode=False, vserial='', internal_ip='')
    instances, metals = '/v2/instances', '/v2/bare-metals'
    detail = f'{instances}/{server["id"]}'
    meta = {'total': 1, 'links': {'next': '', 'prev': ''}}
    lists = {instances: {'instances': [server]}, metals: {'bare_metals': [metal]}, f'{detail}/vpcs': {'vpcs': []}, f'{detail}/vpc2': {'vpcs': []}}
    details = {detail: {'instance': server}, f'{metals}/{metal["id"]}': {'bare_metal': metal},
               f'{detail}/backup-schedule': {'backup_schedule': {'enabled': False, 'type': '', 'next_scheduled_time_utc': '', 'hour': 0, 'dow': 0, 'dom': 0}}}

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != 'Bearer ' + token:
            return 401, {'error': 'unauthorized'}
        if path in lists:
            return 200, {**lists[path], 'meta': meta}
        return (200, details[path]) if path in details else None

    return dict(args=[key, '--resources=instance,bare_metal_server'], hosts=[api], env={'VULTR_API_KEY': token},
                sensitive=[token, console, password], route=route, discovery=list(lists), reads=list(details),
                expected={'vultr_instance': [server['id']], 'vultr_bare_metal_server': [metal['id']]})
