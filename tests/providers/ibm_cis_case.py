# SPDX-License-Identifier: Apache-2.0
"""A CIS domain after the move to rulesets, with every ruleset type and an old filter.

The case also changes rules behind Terraform's back, as a user of the console
does, and applies old configuration to the synthetic API."""
from copy import deepcopy
import json
import re
import shutil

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
    writes = []

    def write(method, path, body):
        """PUT replaces the whole list of rules. PATCH changes one rule."""
        if method == 'PUT' and (path in rulesets or path in entries):
            target = rulesets.get(path) or entries[path]
            target.update(description=body['description'], rules=[
                {'version': '1', 'last_updated': created, **{name: value for name, value in item.items() if name != 'position'}}
                for item in body['rules']])
        else:
            parent, _, rule_id = path.rpartition('/rules/')
            target = rulesets.get(parent, {})
            changed = [item for item in target.get('rules', []) if item['id'] == rule_id]
            if method != 'PATCH' or not changed:
                return None
            changed[0].update(body)
        target['version'] = str(int(target['version']) + 1)
        writes.append((method, path, body))
        return answer(target)

    # Not proxied, so the provider would replace a missing TTL by its default.
    balancer = {'id': 'c' * 32, 'name': 'www.example.test', 'description': 'Web', 'enabled': True, 'proxied': False, 'ttl': 120, 'fallback_pool': 'd' * 32,
                'default_pools': ['d' * 32], 'region_pools': {}, 'pop_pools': {}, 'session_affinity': 'none', 'steering_policy': 'off',
                'created_on': created, 'modified_on': created}
    balancers = f'{domain}/load_balancers'

    waf = f'{domain}/firewall/waf/packages'
    empty = [f'{api}/load_balancers/pools', f'{api}/load_balancers/monitors', f'{api}/workers/scripts', f'{api}/custom_pages',
             *(f'{domain}/{path}' for path in ('dns_records', 'rate_limits', 'firewall/lockdowns', 'firewall/access_rules/rules', 'firewall/ua_rules',
                                               'range/apps', 'pagerules', 'ssl/certificate_packs'))]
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
        if host == cis and method in ('PUT', 'PATCH'):
            return write(method, path, json.loads(body))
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
        if path == balancers:
            return listed([balancer])
        if path == f'{balancers}/{balancer["id"]}':
            return answer(balancer)
        return listed([]) if path in empty else None

    expected = {
        'ibm_cis': [crn],
        'ibm_cis_domain': [f'{zone}:{crn}'],
        'ibm_cis_filter': [f'unused:{zone}:{crn}'],
        'ibm_cis_global_load_balancer': [f'{balancer["id"]}:{zone}:{crn}'],
        'ibm_cis_ruleset': [f'{shared["id"]}:{zone}:{crn}'],
        'ibm_cis_ruleset_entrypoint_version': sorted([f'{custom["phase"]}:{zone}:{crn}', f'{managed["phase"]}:{zone}:{crn}', f'ddos_l7::{crn}']),
        'ibm_cis_ruleset_rule': [f'{item["id"]}:{limits["id"]}:{zone}:{crn}' for item in limits['rules'][:2]],
    }

    def check_hcl(files):
        text = '\n'.join(files.values())
        if not re.search(r'ttl\s+= "?120', text) or 'proxied' in text:
            raise RuntimeError('the load balancer lost its TTL')
        for part in ('/admin', 'application/json', 'score_threshold', 'requests_per_period', 'counting_expression', 'managed_challenge', 'ibm_cis_domain.'):
            if part not in text:
                raise RuntimeError(f'configuration lacks {part}')
        if 'rulesets_response' in text or limits['rules'][2]['id'] in text:
            raise RuntimeError('configuration has a computed block or an unsupported rule')

    entry_id, shared_id = f'{custom["phase"]}:{zone}:{crn}', f'{shared["id"]}:{zone}:{crn}'
    limit_id = f'{limits["rules"][0]["id"]}:{limits["id"]}:{zone}:{crn}'

    def console():
        """Change and add a rule in one ruleset of each Terraform type."""
        custom['rules'][0].update(enabled=False)
        shared['rules'][0].update(action='block')
        limits['rules'][0]['ratelimit'].update(requests_per_period=1)
        for number, item in enumerate((custom, shared, limits)):
            item['rules'].append(rule(f'f{number}', action='block', expression='ip.src eq 198.51.100.7', description='Added in the console'))
            item['version'] = str(int(item['version']) + 1)
        limits['rules'][-1]['ratelimit'] = {'characteristics': ['ip.src'], 'period': 10, 'requests_per_period': 5, 'requests_to_origin': False}

    # One small edit for each type. None of them concerns the rules that the
    # console adds or the settings that it changes.
    edits = {'"Custom rules"': '"Edited rules"', '"Challenge"': '"Edited challenge"', '"Login"': '"Edited login"'}

    def sent(old):
        """The exact requests of the edits, with the rules of an import."""
        def body(item, *more):
            return {**{name: item[name] for name in ('id', 'ref', 'action', 'expression', 'enabled')}, 'description': item.get('description', ''),
                    **{name: item.get(name, {}) for name in more}}

        entry, other, rates = (deepcopy(old[i]) for i in (0, 3, 2))
        entry['description'], other['rules'][0]['description'], rates['rules'][0]['description'] = 'Edited rules', 'Edited challenge', 'Edited login'
        rates['rules'][0]['ratelimit'].pop('requests_to_origin')
        return sorted([
            ('PUT', f'{domain}/rulesets/phases/{entry["phase"]}/entrypoint',
             {'description': entry['description'], 'rules': [body(item, 'action_parameters', 'position') for item in entry['rules']]}),
            ('PUT', f'{domain}/rulesets/{other["id"]}',
             {'description': '', 'rules': [body(item, 'action_parameters', 'position') for item in other['rules']]}),
            ('PATCH', f'{domain}/rulesets/{rates["id"]}/rules/{rates["rules"][0]["id"]}', body(rates['rules'][0], 'ratelimit')),
        ], key=lambda request: request[1])

    def check_changes(cli, run, root, args):
        imported, wrong = deepcopy(zone_rulesets), []

        def reset():
            for item, old in zip(zone_rulesets, deepcopy(imported)):
                item.clear()
                item.update(old)
            writes.clear()

        def expect(what, got, want):
            if got != want:
                wrong.append(f'{what}: got {json.dumps(got)}, want {json.dumps(want)}')

        def plan(directory, *extra):
            """Return the exit code, the changed IDs, and what a refresh changed in state."""
            code = run(directory, cli, 'plan', '-input=false', '-no-color', '-detailed-exitcode', '-out=changes.plan', *extra, allow=(0, 2))
            shown = json.loads(run(directory, cli, 'show', '-json', 'changes.plan'))
            return [code, *(sorted(item['change']['before']['id'] for item in shown.get(name, []) if item['change']['actions'] != ['no-op'])
                            for name in ('resource_changes', 'resource_drift'))]

        def edit_and_apply(directory, old, stage):
            for path in directory.glob('*.tf'):
                text = path.read_text()
                for before, after in edits.items():
                    text = text.replace(before, after)
                path.write_text(text)
            expect(f'{stage} edit', plan(directory)[:2], [2, sorted([entry_id, shared_id, limit_id])])
            text = run(directory, cli, 'show', '-no-color', 'changes.plan').decode()
            run(directory, cli, 'apply', '-input=false', '-no-color', 'changes.plan')
            requests = sorted(writes, key=lambda request: request[1])
            print('REQUESTS', cli, stage, json.dumps(requests), flush=True)
            expect(f'{stage} requests', [list(request) for request in requests], [list(request) for request in sent(old)])
            return text

        def rule_ids():
            return [[item['id'] for item in ruleset['rules']] for ruleset in (custom, shared, limits)]

        try:
            stale = root / f'stale-{cli}'
            shutil.copytree(root / 'generated', stale, symlinks=True)
            state, = stale.rglob('terraform.tfstate')
            directory = state.parent
            # OpenTofu can exit 2 for a refresh that changes no object.
            expect('unchanged refresh', plan(directory, '-refresh-only')[1:], [[], []])
            custom['version'] = '9'
            expect('new version', plan(directory)[:2], [0, []])
            expect('new version refresh', plan(directory, '-refresh-only')[1:], [[], [entry_id]])
            console()
            removed = limits['rules'].pop(1)['id']
            expect('console changes', plan(directory)[:2], [0, []])
            # Only an entry point has a computed copy of what CIS returns.
            expect('console changes refresh', plan(directory, '-refresh-only')[1:], [[], [entry_id]])
            text = run(directory, cli, 'show', '-no-color', 'changes.plan').decode()
            expect('refresh shows a console rule', text.count('ip.src eq 198.51.100.7'), 1)
            before = deepcopy(zone_rulesets)
            run(directory, cli, 'apply', '-input=false', '-no-color', '-auto-approve')
            expect('apply without an edit', [writes, zone_rulesets], [[], before])
            text = edit_and_apply(directory, imported, 'stale')
            expect('plan shows a console rule', 'ip.src eq 198.51.100.7' in text, False)
            # Both PUT requests removed the added rule. PATCH left the others alone.
            kept = [[item['id'] for item in ruleset['rules']] for ruleset in (imported[0], imported[3], imported[2])]
            kept[2] = [name for name in kept[2] if name != removed] + ['f2'.ljust(32, '0')]
            expect('rules after a stale apply', rule_ids(), kept)
            expect('settings after a stale apply', [custom['rules'][0]['enabled'], shared['rules'][0]['action'],
                                                    limits['rules'][0]['ratelimit']['requests_per_period']], [True, 'managed_challenge', 100])
            # The safe way: import again directly before the edit.
            reset()
            console()
            changed, ids = deepcopy(zone_rulesets), rule_ids()
            fresh = root / f'again-{cli}'
            log = run(root, *args, f'--path-output={fresh}', f'--report=again-{cli}.json').decode()
            expect('import warnings', log.count('the IBM provider does not compare CIS rules'), 1)
            state, = fresh.rglob('terraform.tfstate')
            run(state.parent, cli, 'init', '-input=false', '-no-color', '-backend=false')
            expect('new import', plan(state.parent)[:2], [0, []])
            # Users copy the rules into a configuration that has the old state.
            merged = root / f'merged-{cli}'
            shutil.copytree(root / 'generated', merged, symlinks=True)
            old_state, = merged.rglob('terraform.tfstate')
            for path in state.parent.glob('*.tf'):
                shutil.copy(path, old_state.parent)
            expect('copied rules', plan(old_state.parent)[:2], [2, sorted([entry_id, shared_id, limit_id])])
            edit_and_apply(old_state.parent, changed, 'fresh')
            expect('rules after a new import', rule_ids(), ids)
        finally:
            reset()
        if wrong:
            raise RuntimeError(f'{cli}: ' + '; '.join(wrong))

    optional = 'IBM offers it only with some plans or permissions, or replaced it. The import skips and reports the type.'
    ids = [identity for identities in expected.values() for identity in identities]
    return {
        # The settings of a domain have the ID of the domain.
        **base, 'args': [key, '--region=us-east', '--resources=ibm_cis', '--filter=Name=id;Value=' + ':'.join(f"'{i}'" for i in ids),
                         *(f'--filter=cis_{kind}_settings=none' for kind in ('domain', 'cache', 'tls'))],
        'strict_exempt': {'not-found': 'the filters leave domain settings out with IDs that do not exist'},
        'hosts': [*base['hosts'], catalog, controller, search, cis],
        'discovery': [*(path for _, path in lists), f'{api}/zones', f'{api}/rulesets', f'{domain}/rulesets', *rulesets, waf, f'{domain}/filters',
                      f'{domain}/routing/smart_routing', balancers, *empty],
        'deny_exempt': {path: optional for path in (f'{api}/rulesets', f'{domain}/rulesets', *rulesets, waf, f'{domain}/filters',
                                                   f'{domain}/routing/smart_routing', f'{domain}/rate_limits', f'{domain}/range/apps')},
        # The provider does not read single rules.
        'reads': [*(path for _, path in reads), domain, filter_path, *entries, f'{domain}/rulesets/{shared["id"]}', f'{balancers}/{balancer["id"]}'],
        'expected': expected, 'route': route, 'check_hcl': check_hcl, 'check_changes': check_changes,
    }
