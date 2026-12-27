# SPDX-License-Identifier: Apache-2.0
"""A CIS domain after the move to rulesets, with every ruleset type and an old filter."""
import json

from ibm_case import case as vpc_case


def case(key):
    base = vpc_case(key)
    group, created = 'b' * 32, '2025-01-01T00:00:00Z'
    catalog, controller = 'globalcatalog.cloud.ibm.com', 'resource-controller.cloud.ibm.com'
    search, cis = 'api.global-search-tagging.cloud.ibm.com', 'api.cis.cloud.ibm.com'
    token = next(secret for secret in base['sensitive'] if secret.count('.') == 2)
    guid, zone = '11111111-0000-4000-8000-000000000001', '9' * 32
    service_id, plan_id = '22222222-0000-4000-8000-000000000001', '33333333-0000-4000-8000-000000000001'
    crn = f'crn:v1:bluemix:public:internet-svcs:global:a/{"a" * 32}:{guid}::'
    api, domain = f'/v1/{crn}', f'/v1/{crn}/zones/{zone}'
    instance = {'id': crn, 'guid': guid, 'crn': crn, 'name': 'edge', 'state': 'active', 'region_id': 'global', 'resource_id': service_id,
                'resource_plan_id': plan_id, 'resource_group_id': group, 'parameters': {},
                'resource_group_crn': f'crn:v1:bluemix:public:resource-controller::a/{"a" * 32}::resource-group:{group}'}
    details = {'id': zone, 'name': 'example.test', 'status': 'active', 'paused': False, 'type': 'full',
               'name_servers': ['ns1.example.test', 'ns2.example.test'], 'original_name_servers': []}

    def ruleset(number, kind, phase, *rules, description=''):
        return {'id': str(number) * 32, 'kind': kind, 'name': 'default', 'phase': phase, 'version': '2', 'last_updated': created,
                'description': description, 'rules': [rule(f'{number}{i}', **fields) for i, fields in enumerate(rules)]}

    def rule(prefix, **fields):
        rule_id = prefix.ljust(32, '0')
        return {'id': rule_id, 'ref': rule_id, 'version': '1', 'last_updated': created, 'enabled': True, 'expression': 'true', **fields}

    blocked = 'http.request.uri.path contains "/admin"'
    custom = ruleset(
        1, 'zone', 'http_request_firewall_custom',
        {'action': 'block', 'expression': blocked, 'description': 'No admin pages',
         'action_parameters': {'response': {'status_code': 403, 'content': '{"error": "denied"}', 'content_type': 'application/json'}}},
        {'action': 'skip', 'expression': 'ip.src eq 192.0.2.1', 'enabled': False, 'logging': {'enabled': True},
         'action_parameters': {'ruleset': 'current', 'phases': ['http_ratelimit'], 'products': ['waf', 'hot']}},
        description='Custom rules')
    managed = ruleset(2, 'zone', 'http_request_firewall_managed', {
        'action': 'execute', 'description': 'OWASP', 'action_parameters': {'id': '8' * 32, 'version': 'latest', 'overrides': {
            'action': 'log', 'enabled': True, 'categories': [{'category': 'wordpress', 'enabled': False}],
            'rules': [{'id': '7' * 32, 'enabled': True, 'action': 'block', 'score_threshold': 60}]}}})
    limits = ruleset(
        3, 'zone', 'http_ratelimit',
        {'action': 'block', 'description': 'Login', 'ratelimit': {
            'characteristics': ['cf.colo.id', 'ip.src'], 'period': 60, 'requests_per_period': 100, 'mitigation_timeout': 600,
            'counting_expression': 'http.response.code eq 401', 'requests_to_origin': False}},
        {'action': 'log', 'enabled': False, 'ratelimit': {'characteristics': ['cf.colo.id', 'ip.src'], 'period': 10, 'requests_per_period': 5,
                                                         'mitigation_timeout': 0, 'requests_to_origin': False}},
        # The provider would drop this setting in an update.
        {'action': 'block', 'ratelimit': {'characteristics': ['cf.colo.id'], 'period': 10, 'requests_per_period': 5, 'requests_to_origin': True}})
    shared = ruleset(4, 'custom', 'http_request_firewall_custom', {'action': 'managed_challenge', 'description': 'Challenge'})
    instance_entry = ruleset(5, 'root', 'ddos_l7', {'action': 'execute', 'action_parameters': {'id': '6' * 32}})
    vendor = ruleset(8, 'managed', 'http_request_firewall_managed')
    zone_rulesets = [custom, managed, limits, shared]

    def summary(item):
        return {name: value for name, value in item.items() if name != 'rules'}

    def answer(result, **more):
        return 200, {'success': True, 'errors': [], 'messages': [], 'result': result, **more}

    def listed(items):
        return answer(items, result_info={'page': 1, 'per_page': 100, 'count': len(items), 'total_count': len(items)})

    # CIS converts the first custom rule into a filter. The other filter is unused.
    filters = [{'id': name, 'paused': False, 'description': name, 'expression': expression, 'created_on': created, 'modified_on': created}
               for name, expression in (('converted', blocked), ('unused', 'ip.src eq 192.0.2.99'))]
    filter_path = f'{domain}/filters/unused'
    entries = {f'{domain}/rulesets/phases/{item["phase"]}/entrypoint': item for item in (custom, managed)}
    entries[f'{api}/rulesets/phases/ddos_l7/entrypoint'] = instance_entry
    rulesets = {**{f'{domain}/rulesets/{item["id"]}': item for item in zone_rulesets},
                f'{api}/rulesets/{instance_entry["id"]}': instance_entry}
    waf = f'{domain}/firewall/waf/packages'
    empty = [f'{api}/load_balancers/pools', f'{api}/load_balancers/monitors', f'{api}/workers/scripts', f'{api}/custom_pages',
             *(f'{domain}/{path}' for path in ('dns_records', 'rate_limits', 'firewall/lockdowns', 'firewall/access_rules/rules', 'firewall/ua_rules',
                                               'range/apps', 'pagerules', 'ssl/certificate_packs', 'load_balancers'))]
    lists = {(catalog, '/api/v1/'): {'offset': 0, 'count': 1, 'resource_count': 1,
                                     'resources': [{'id': service_id, 'name': 'internet-svcs', 'kind': 'service'}]},
             (controller, '/v2/resource_instances'): {'rows_count': 1, 'resources': [instance]}}
    reads = {(catalog, f'/api/v1/{plan_id}'): {'id': plan_id, 'kind': 'plan', 'name': 'enterprise-advanced'},
             (controller, f'/v2/resource_instances/{crn}'): instance}

    def route(method, host, path, query, headers, body):
        if host not in (catalog, controller, search, cis):
            return base['route'](method, host, path, query, headers, body)
        if token not in (headers.get('Authorization', '').removeprefix('Bearer '), headers.get('X-Auth-User-Token', '').removeprefix('Bearer ')):
            return None
        if (host, path) == (search, '/v3/resources/search') and method == 'POST' and guid in json.loads(body)['query']:
            return 200, {'items': [{'crn': crn, 'tags': ['environment:prod']}]}
        if method != 'GET':
            return None
        if (host, path) in lists or (host, path) in reads:
            return 200, lists.get((host, path)) or reads[host, path]
        if host != cis:
            return None
        if path == f'{api}/zones':
            return listed([details])
        if path == domain:
            return answer(details)
        if path == f'{api}/rulesets':
            return answer([summary(instance_entry), summary(vendor)])
        if path == f'{domain}/rulesets':
            if 'cursor' not in query:
                return answer([summary(item) for item in (vendor, custom, managed)], result_info={'cursors': {'after': 'second'}})
            return answer([summary(item) for item in (limits, shared)]) if query['cursor'] == ['second'] else None
        if path in rulesets or path in entries:
            return answer(rulesets.get(path) or entries[path])
        if path == waf:  # The domain has moved to managed rules.
            return 400, {'success': False, 'errors': [{'code': 1002, 'message': 'the zone uses managed rules'}], 'messages': [], 'result': None}
        if path == f'{domain}/routing/smart_routing':
            return 404, {'success': False, 'errors': [{'code': 10000, 'message': 'not in the plan'}], 'messages': [], 'result': None}
        if path == f'{domain}/filters':
            return listed(filters)
        if path == filter_path:
            return answer(filters[1])
        return listed([]) if path in empty else None

    expected = {
        'ibm_cis': [crn],
        'ibm_cis_domain': [f'{zone}:{crn}'],
        'ibm_cis_filter': [f'unused:{zone}:{crn}'],
        'ibm_cis_ruleset': [f'{shared["id"]}:{zone}:{crn}'],
        'ibm_cis_ruleset_entrypoint_version': sorted([f'{custom["phase"]}:{zone}:{crn}', f'{managed["phase"]}:{zone}:{crn}', f'ddos_l7::{crn}']),
        'ibm_cis_ruleset_rule': [f'{item["id"]}:{limits["id"]}:{zone}:{crn}' for item in limits['rules'][:2]],
    }

    def check_hcl(files):
        text = '\n'.join(files.values())
        for part in ('/admin', 'application/json', 'score_threshold', 'requests_per_period', 'counting_expression', 'managed_challenge', 'ibm_cis_domain.'):
            if part not in text:
                raise RuntimeError(f'configuration lacks {part}')
        if 'rulesets_response' in text or limits['rules'][2]['id'] in text:
            raise RuntimeError('configuration has a computed block or an unsupported rule')

    optional = 'IBM offers it only with some plans or permissions, or replaced it. The import skips and reports the type.'
    ids = [identity for identities in expected.values() for identity in identities]
    return {
        # The settings of a domain have the ID of the domain.
        **base, 'args': [key, '--region=us-east', '--resources=ibm_cis', '--filter=Name=id;Value=' + ':'.join(f"'{i}'" for i in ids),
                         *(f'--filter=cis_{kind}_settings=none' for kind in ('domain', 'cache', 'tls'))],
        'strict_exempt': {'not-found': 'the filters leave domain settings out with IDs that do not exist'},
        'hosts': [*base['hosts'], catalog, controller, search, cis],
        'discovery': [*(path for _, path in lists), f'{api}/zones', f'{api}/rulesets', f'{domain}/rulesets', *rulesets, waf, f'{domain}/filters',
                      f'{domain}/routing/smart_routing', *empty],
        'deny_exempt': {path: optional for path in (f'{api}/rulesets', f'{domain}/rulesets', *rulesets, waf, f'{domain}/filters',
                                                   f'{domain}/routing/smart_routing', f'{domain}/rate_limits', f'{domain}/range/apps')},
        # The provider does not read single rules.
        'reads': [*(path for _, path in reads), domain, filter_path, *entries, f'{domain}/rulesets/{shared["id"]}'],
        'expected': expected, 'route': route, 'check_hcl': check_hcl,
    }
