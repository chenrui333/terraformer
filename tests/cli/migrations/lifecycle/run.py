# SPDX-License-Identifier: Apache-2.0
"""Replay synthetic observations through the compiled CLI; never execute a migration."""
import json
import re
import subprocess
import sys
import tempfile
from pathlib import Path


REGION = 'us-east-1'
ACCOUNTS = {'source': '111111111111', 'destination': '222222222222'}
TYPES = {'hub': 'aws_vpc', 'private': 'aws_subnet', 'shared': 'aws_subnet', 'app': 'aws_autoscaling_group'}
PERMISSIONS = {'aws_vpc': 'ec2:DescribeVpcs', 'aws_subnet': 'ec2:DescribeSubnets',
               'aws_autoscaling_group': 'autoscaling:DescribeAutoScalingGroups'}
IDS = {
    'source': {'hub': 'vpc-11111111', 'private': 'subnet-11111111', 'shared': 'subnet-11111112', 'app': 'blue-checkout'},
    'destination': {'hub': 'vpc-22222222', 'private': 'subnet-22222221', 'shared': 'subnet-22222222', 'app': 'green-checkout'},
}
KEYS = {f'{side}.{name}': f'aws/{account}/{REGION}/{TYPES[name]}/{id_}'
        for side, account in ACCOUNTS.items() for name, id_ in IDS[side].items()}
POLICIES = {
    'dual': [('source.app', 'dual_running', {}), ('destination.app', 'dual_running', {})],
    'network': [('source.hub', 'shared_network', {})],
    'conflict': [('destination.app', 'excluded', {}), ('destination.app', 'retained', {}),
                 ('source.app', 'deferred', {'expires': '2000-01-01'})],
    'missing': [('destination.private', 'shared_network', {}), ('source.app', 'manual', {'partition': 'aws-cn'})],
}


def write(folder, name, value):
    path = folder / f'{name}.json'
    path.write_text(json.dumps(value) + '\n')
    return path


def inventory(side, phase, day):
    ids = IDS[side]
    rows = {kind: [] for kind in PERMISSIONS}

    def add(name, config, *dependencies):
        links = [{'type': TYPES[dep], 'relation': TYPES[dep][4:], 'id': ids[dep]} for dep in dependencies]
        rows[TYPES[name]].append({'id': ids[name], 'ownership': 'account', 'evidence': ['caller-account'],
                                  'config': config, 'links': links})

    add('hub', {'cidr': '10.40.0.0/16', 'tenancy': 'default', 'secondary_cidrs': '(not set)'})
    if phase != 'denied':
        for i, name in enumerate(('private', 'shared'), 1):
            add(name, {'cidr': f'10.40.{i}.0/24', 'zone_id': f'use1-az{i}', 'public_ip_on_launch': 'false',
                       'assign_ipv6_address_on_creation': 'false', 'enable_dns64': 'false', 'ipv6_native': 'false'}, 'hub')
    if phase != 'network':
        add('app', {'min_size': '0', 'max_size': '4', 'desired_capacity': '0' if phase == 'drained' else '2',
                    'health_check_type': 'ELB', 'health_check_grace_period': '300',
                    'max_instance_lifetime': '(not set)', 'on_demand_percentage': '(not set)'},
            'private', 'shared')
    return {'version': 2, 'provider': 'aws', 'account': ACCOUNTS[side], 'region': REGION,
            'provenance': {'partition': 'aws', 'endpoint_region': REGION, 'terraformer_version': '0.19.0',
                           'started_at': f'2026-04-{day:02d}T10:00:00Z', 'completed_at': f'2026-04-{day:02d}T10:05:00Z',
                           'selected_types': list(rows), 'read_permissions': PERMISSIONS},
            'collections': [{'type': kind, 'permission': PERMISSIONS[kind], 'resources': resources,
                             'status': 'denied' if phase == 'denied' and kind == 'aws_subnet' else 'complete'}
                            for kind, resources in rows.items()]}


def workspaces(phase):
    network, workload = ['hub', 'shared'], []
    (network if phase in ('network', 'unowned') else workload).append('private')
    if phase in ('running', 'drained', 'duplicate', 'denied'):
        workload.append('app')
    if phase in ('duplicate', 'denied'):
        network.append('app')
    return network, workload


def state(side, number, names, serial):
    registry = 'terraform.io' if side == 'source' else 'opentofu.org'
    return {'version': 4, 'serial': serial, 'lineage': f'c01dcafe-0000-4000-800{number}-{ACCOUNTS[side]}',
            'resources': [{'mode': 'managed', 'provider': f'provider["registry.{registry}/hashicorp/aws"]',
                           'type': TYPES[name], 'name': f'private_address_{name}',
                           'instances': [{'attributes': {'id': IDS[side][name]}}]} for name in names]}


def inputs(folder, step, day):
    args = ['migration-review', '--mapping', 'mapping.json']
    for side, account in ACCOUNTS.items():
        phase = step[side]
        args.extend([f'--{side}', write(folder, side, inventory(side, phase, day))])
        prefix = '--destination-' if side == 'destination' else '--'
        for i, names in enumerate(workspaces(phase), 1):
            path = write(folder, f'{side}-{i}', state(side, i, names, day))
            args.extend([prefix + 'state', path, prefix + 'bind', f'{i}:aws:{account}:{REGION}'])
    if 'policy' in step:
        declarations = [{'side': target.split('.')[0], 'key': KEYS[target], 'partition': 'aws',
                         'classification': kind, 'owner': 'private_owner', 'reason': 'private_reason',
                         'reference': 'private_ticket', **options}
                        for target, kind, options in POLICIES[step['policy']]]
        args.extend(['--policy', write(folder, 'policy', {'version': 1, 'declarations': declarations})])
    return args


def check_review(step, report):
    assert report['version'] == 2
    names = {key: name for name, key in KEYS.items()}
    nodes = {}
    numbers = {}
    for side, view in [('source', report), ('destination', report['destination'])]:
        phase = step[side]
        numbers[side] = {n['number']: names[n['key']] for n in view['nodes']}
        expected = set() if phase == 'denied' else {('private', 'hub'), ('shared', 'hub')}
        if phase != 'network':
            expected.update({('app', 'private'), ('app', 'shared')})
        actual = [(numbers[side][e['from']], numbers[side][e['to']]) for e in view['edges']]
        assert sorted(actual) == sorted((f'{side}.{x}', f'{side}.{y}') for x, y in expected), (step, actual)
        assert not any(e['inferred'] or e['cross_account'] for e in view['edges'])
        for node in view['nodes']:
            name = names[node['key']]
            nodes[name] = node
            if node.get('source_item'):
                owners = [i for i, ws in enumerate(workspaces(phase), 1) if name.split('.')[1] in ws]
                assert node['states'] == owners, (step, node)
            assert ('ready_for_review' in node['reasons']) == (step['review'] == 0), (step, node)
    for item in step.get('findings', []):
        key, reason = item.split(':')
        assert reason in nodes[key]['reasons'], (step, nodes[key])
    decisions = []
    for d in report.get('decisions', []):
        side = d['side']
        target = numbers[side][d['node']] if 'node' in d else side
        if 'node' in d:
            assert nodes[target]['blocked'] and 'policy_' + d['status'] in nodes[target]['reasons']
        assert re.fullmatch('[0-9a-f]{64}', d.pop('fingerprint'))
        decisions.append(f"{target}:{d['classification']}:{d['status']}")
    assert sorted(decisions) == sorted(step.get('decisions', [])), (step, decisions)
    for view in (report, report['destination']):
        view.pop('observation')
        for node in view['nodes']:
            node.pop('key')


def check_diff(step, diff):
    assert diff['version'] == 1
    names = {key: name for name, key in KEYS.items()}
    events = []
    for event in diff['events']:
        target = event['side']
        if 'key' in event:
            target = names[event.pop('key')]
            side, name = target.split('.')
            assert side == event['side'] and TYPES[name] == event['type'] and event['service']
        events.append(f"{target}:{event['kind']}")
    if step['diff'] == 0:
        assert sorted(events) == sorted(step['events']), (step, events)
    else:
        assert set(step['events']) <= set(events), (step, events)
    if step['name'] == 'interrupted-read':
        assert not any(e.endswith(':missing_from_complete_scan') for e in events)


def check_html(step, current, progress):
    renderer = Path(__file__).resolve().parents[4] / 'tools/migration-html/render.py'
    output = current.with_suffix('.html')
    args = [sys.executable, '-B', renderer, current, output]
    if progress is not None:
        args.extend(['--progress', write(current.parent, 'progress', progress)])
    subprocess.run(args, check=True, timeout=20)
    page = output.read_text(encoding='utf-8')
    assert not any(token in page for token in (*ACCOUNTS.values(), 'private_', 'checkout', 'vpc-', 'subnet-',
                                              '"key":', '"fingerprint":', '"lineages":')), step['name']
    payload = page.split('id="data">')[1].split('</script>')[0]
    assert 'unrecognized' not in payload, step['name']
    data = json.loads(payload)
    assert data['sides'][0]['code'] == step['review']
    if progress is not None:
        assert data['progress']['code'] == step['diff']
        counts = {}
        for event in progress['events']:
            column = 0 if event['side'] == 'source' else 1
            counts.setdefault(event['kind'], [0, 0])[column] += 1
        assert data['progress']['events'] == [[kind, *counts[kind]] for kind in sorted(counts)], step['name']


def replay(binary, folder):
    def run(args, code, private=False):
        p = subprocess.run([binary, *args, '--detailed-exitcode', *(['--show-identities'] if private else [])],
                           cwd=folder, env={'HOME': str(folder)}, stdin=subprocess.DEVNULL,
                           capture_output=True, text=True, timeout=20)
        assert p.returncode == code and not p.stderr, (step['name'], code, p.returncode, p.stderr)
        assert 'private_' not in p.stdout and 'c01dcafe-' not in p.stdout
        if not private:
            assert not any(token in p.stdout for token in (*ACCOUNTS.values(), 'checkout', 'vpc-', 'subnet-',
                                                          '"key":', '"observation":', '"fingerprint":'))
        result = json.loads(p.stdout)
        assert result['exit_code'] == code
        return result

    write(folder, 'mapping', {'left': {'account': ACCOUNTS['source'], 'region': REGION},
                              'right': {'account': ACCOUNTS['destination'], 'region': REGION},
                              'pairs': [{'logical_id': name, 'type': kind, 'left': IDS['source'][name],
                                         'right': IDS['destination'][name]} for name, kind in TYPES.items()]})
    previous = None
    for day, step in enumerate(json.loads(Path(__file__).with_name('expected.json').read_text()), 1):
        args = inputs(folder, step, day)
        review = run(args, step['review'], private=True)
        current = write(folder, step['name'], review)
        check_review(step, review)
        assert run(args, step['review']) == review, step['name']
        if previous:
            args = ['migration-diff', '--before', previous, '--after', current]
            diff = run(args, step['diff'], private=True)
            check_html(step, current, diff)
            check_diff(step, diff)
            assert run(args, step['diff']) == diff, step['name']
        else:
            check_html(step, current, None)
        previous = current
        print('lifecycle:', step['name'], 'review', step['review'], 'diff', step.get('diff', '-'))


if __name__ == '__main__':
    with tempfile.TemporaryDirectory() as work:
        replay(Path(sys.argv[1]).resolve(), Path(work))
