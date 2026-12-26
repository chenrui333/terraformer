# SPDX-License-Identifier: Apache-2.0
"""Run only inside the offline CLI container."""
import json
import re
import shlex
import subprocess
from pathlib import Path
from urllib.parse import unquote_plus


def review_scenarios(binary, profile, home):
    check_outcomes(binary, home)
    for scenario in ('account', 'database', 'partial', 'eks', 'retirement'):
        check_bilateral(binary, profile, home, Path(__file__).parent / 'migrations' / scenario)
    for scenario in ('account', 'database', 'partial', 'eks'):
        folder = Path(__file__).parent / 'migrations' / scenario
        expected = json.loads((folder / 'expected.json').read_text())
        args = expected['args']

        def run(code, *options, failure=False):
            p = subprocess.run([binary, 'migration-review', *args, *options], cwd=folder,
                               env={'HOME': str(home)}, stdin=subprocess.DEVNULL,
                               capture_output=True, text=True, timeout=20)
            assert p.returncode == code, (profile, scenario, p.returncode, p.stderr, p.stdout[:300])
            assert bool(p.stderr) == failure and bool(p.stdout) != failure, (scenario, p.stderr)
            return p.stdout

        if scenario == 'eks' and profile.startswith('infra'):
            run(1, failure=True)
            continue
        detailed = '--detailed-exitcode'
        code = expected['exit_code']
        redacted = run(0)
        assert run(code, detailed) == redacted
        assert '111111111111' not in redacted and '"key":' not in redacted
        report = json.loads(run(code, detailed, '--show-identities'))
        assert report['version'] == 1 and report['exit_code'] == code != 0
        nodes = {n['key']: n for n in report['nodes']}
        if scenario == 'database':
            cluster = nodes['aws/111111111111/us-east-1/aws_rds_cluster/ledger']
            for member in ('ledger-writer', 'ledger-reader'):
                instance = nodes[f'aws/111111111111/us-east-1/aws_rds_cluster_instance/{member}']
                assert not instance.get('cycle') and cluster['stage'] < instance['stage'], (cluster, instance)
        assert len(report['edges']) == expected['edges'], (scenario, len(report['edges']))
        for key, owners in expected['owners'].items():
            assert nodes[key]['states'] == owners, (scenario, key, nodes[key])
        for key, reasons in expected['reasons'].items():
            assert set(reasons) <= set(nodes[key]['reasons']), (scenario, key, nodes[key])
        assert not any('ready_for_review' in n['reasons'] for n in nodes.values())
        assert 'Review only' in run(code, detailed, '--format', 'markdown')
        assert run(code, detailed, '--format', 'mermaid').startswith('flowchart LR')
        assert run(code, detailed, '--format', 'dot').startswith('digraph review')
        assert f'outcome: {code}' in run(code, detailed, '--format', 'summary')
        run(1, '--impact', 'unknown', failure=True)
        target = next(n for n in nodes.values() if n['dependents'])
        result = json.loads(run(code, detailed, '--impact', target['key']))
        assert result['impact_root'] == target['number']
        assert len(result['impact']) >= target['dependents']
        assert target['number'] not in result['impact']
        print(f'{profile}: {scenario}: {len(nodes)} nodes, {len(report["edges"])} edges, exit {code}')


def check_bilateral(binary, profile, home, folder):
    """Run the documented commands directly, never through a shell."""
    examples = (folder / 'bilateral.md').read_text()
    commands = re.findall(r'^```sh\n(.*?)^```$', examples, re.M | re.S)
    cases = json.loads((folder / 'bilateral.json').read_text())
    assert cases, folder
    for command, case in zip(commands, cases, strict=True):
        args = shlex.split(command.replace('\\\n', ''))
        assert args[:2] == ['terraformer', 'migration-review']
        label = (profile, folder.name, case['case'])

        def run(options, code):
            p = subprocess.run([binary, *options], cwd=folder, env={'HOME': str(home)},
                               stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=20)
            assert p.returncode == code, (label, p.returncode, p.stderr, p.stdout[:300])
            return p

        if '--kubernetes-file' in args and profile.startswith('infra'):
            p = run(args[1:], 1)
            assert not p.stdout and 'Kubernetes' in p.stderr, label
            continue
        p = run(args[1:], case['exit_code'])
        if 'error' in case:
            assert not p.stdout and case['error'] in p.stderr, (label, p.stderr)
            continue
        assert not p.stderr, (label, p.stderr)
        review = json.loads(p.stdout)
        assert review['version'] == 2 and review['exit_code'] == case['exit_code'], label
        check_side(review, case['source'], label)
        check_side(review['destination'], case['destination'], label)
        pairs = json.loads((folder / args[args.index('--mapping') + 1]).read_text())['pairs']
        expected = {(p['type'], p['left'], p['right']) for p in pairs if p['logical_id'] in case['matches']}
        actual = []
        for match in review.get('matches', []):
            kind = match['type']
            ids = []
            for side, position in ((review, 'source_item'), (review['destination'], 'destination_item')):
                key, = [n['key'] for n in side['nodes'] if n.get('type') == kind
                        and n.get('source_item') == match[position]]
                ids.append(unquote_plus(key.split('/')[-1]))
            actual.append((kind, *ids))
        assert len(actual) == len(case['matches']) and set(actual) == expected, (label, actual)
        if 'coverage' in case:
            coverage = {c['type']: [c['source'], c['destination']] for c in review['coverage']}
            for kind, statuses in case['coverage'].items():
                assert coverage[kind] == statuses, (label, coverage)
        redacted = run([v for v in args[1:] if v != '--show-identities'], case['exit_code'])
        assert not redacted.stderr and '"key":' not in redacted.stdout, label
        for account in ('111111111111', '222222222222', '333333333333', '444444444444'):
            assert account not in redacted.stdout, label
        private = home / 'private-review.json'
        private.write_text(p.stdout)
        public = home / 'redacted-review.json'
        public.write_text(redacted.stdout)
        diff = ['migration-diff', '--before', private, '--after']
        repeated = run([*diff, private, '--detailed-exitcode'], 3)
        assert 'freshness_unverified' in {e['kind'] for e in json.loads(repeated.stdout)['events']}, label
        assert '"key":' not in repeated.stdout and not repeated.stderr, label
        rejected = run([*diff, public], 1)
        assert not rejected.stdout and '--show-identities' in rejected.stderr, label
        for side in (review, review['destination']):
            observation = side.pop('observation')
            assert observation['account'] and observation['region'] and observation['partition'], label
            assert all(not token or re.fullmatch('[a-f0-9]{64}', token)
                       for token in observation['lineages'] or []), label
            for node in side['nodes']:
                node.pop('key')
        assert json.loads(redacted.stdout) == review, label
        print(*label, 'exit', case['exit_code'])


def check_side(side, expected, label):
    nodes = {n['key']: n for n in side['nodes']}
    assert not any('ready_for_review' in n['reasons'] for n in nodes.values()), label
    for key, (owners, *reasons) in expected['nodes'].items():
        node = nodes[key]
        assert node['states'] == owners and set(reasons) <= set(node['reasons']), (label, node)
    edges = {(e['from'], e['to']) for e in side['edges']}
    for consumer, dependency in expected['edges']:
        assert (nodes[consumer]['number'], nodes[dependency]['number']) in edges, (label, consumer, dependency)

def check_outcomes(binary, home):
    """Check lower-priority decisions separately from partial coverage."""
    source = {'version': 1, 'provider': 'aws', 'account': '111111111111', 'region': 'us-east-1',
              'collections': [{'type': 'aws_vpc', 'status': 'complete', 'resources': [
                  {'id': 'vpc-11111111', 'ownership': 'account', 'evidence': ['caller-account'],
                   'config': {'tenancy': 'default', 'cidr': '10.0.0.0/16', 'secondary_cidrs': '(not set)'}}]}]}
    row = source['collections'][0]['resources'][0]
    state = {'version': 4, 'resources': [{'mode': 'managed', 'type': 'aws_vpc', 'name': 'network',
             'provider': 'provider["registry.terraform.io/hashicorp/aws"]',
             'instances': [{'attributes': {'id': row['id'],
                 'arn': 'arn:aws:ec2:us-east-1:111111111111:vpc/vpc-11111111'}}]}]}
    (home / 'source').write_text(json.dumps(source))
    (home / 'ownership').write_text(json.dumps(state))
    (home / 'empty-state').write_text('{"version":4,"resources":[]}')
    (home / 'pairs').write_text(json.dumps({
        'left': {'account': '111111111111', 'region': 'us-east-1'},
        'right': {'account': '111111111111', 'region': 'us-east-1'},
        'pairs': [{'type': 'aws_vpc', 'left': row['id'], 'right': 'vpc-22222222', 'logical_id': 'replacement'}]}))

    def check(code, left, right, *extra):
        p = subprocess.run([binary, 'migration-review', '--source', left, '--destination', right,
                            '--detailed-exitcode', *extra], cwd=home, env={'HOME': str(home)},
                           capture_output=True, text=True, timeout=15, stdin=subprocess.DEVNULL)
        assert p.returncode == code and not p.stderr, (code, p.returncode, p.stderr, p.stdout[:500])
        review = json.loads(p.stdout)
        assert review['exit_code'] == code
        assert any('ready_for_review' in n['reasons'] for n in review['nodes']) == (code == 0)

    check(6, 'source', 'source', '--state', 'ownership')
    (home / 'self-pair').write_text((home / 'pairs').read_text().replace('vpc-22222222', row['id']))
    check(6, 'source', 'source', '--state', 'ownership', '--mapping', 'self-pair')
    row['id'] = 'vpc-22222222'
    (home / 'replacement').write_text(json.dumps(source))
    check(0, 'source', 'replacement', '--state', 'ownership', '--mapping', 'pairs')
    pairs = json.loads((home / 'pairs').read_text())
    pairs['pairs'].append({'type': 'aws_vpc', 'left': 'vpc-99999999', 'right': 'vpc-99999999',
                           'logical_id': 'unobserved'})
    (home / 'absent-pair').write_text(json.dumps(pairs))
    check(3, 'source', 'replacement', '--state', 'ownership', '--mapping', 'absent-pair')
    p = subprocess.run([binary, 'migration-review', '--source', 'source', '--destination', 'replacement',
                        '--state', 'ownership', '--workspaces', 'absent.json', '--mapping', 'pairs'],
                       cwd=home, env={'HOME': str(home)}, capture_output=True, text=True, timeout=15)
    assert p.returncode == 1 and not p.stdout and '--workspaces' in p.stderr and '--mapping' not in p.stderr
    row['config']['tenancy'] = 'dedicated'
    (home / 'changed').write_text(json.dumps(source))
    check(2, 'source', 'changed', '--state', 'ownership', '--mapping', 'pairs')
    source['collections'][0]['resources'] = []
    (home / 'empty-source').write_text(json.dumps(source))
    source['region'] = 'us-west-2'
    source['collections'][0]['resources'] = [row]
    (home / 'additional').write_text(json.dumps(source))
    check(3, 'empty-source', 'empty-source', '--context', 'additional', '--state', 'empty-state',
          '--bind', '1:aws:111111111111:us-east-1')
    # Bucket identity alone establishes no configuration parity.
    source['region'] = 'us-east-1'
    source['collections'][0]['type'] = 'aws_s3_bucket'
    row.pop('config')
    for name in ('original-bucket', 'replacement-bucket'):
        row['id'] = name
        (home / name).write_text(json.dumps(source))
    state['resources'][0].update(type='aws_s3_bucket', instances=[{'attributes': {'id': 'original-bucket'}}])
    (home / 'buckets').write_text(json.dumps(state))
    pairs['pairs'] = [{'type': 'aws_s3_bucket', 'left': 'original-bucket', 'right': 'replacement-bucket',
                       'logical_id': 'logs'}]
    (home / 'bucket-pairs').write_text(json.dumps(pairs))
    check(3, 'original-bucket', 'replacement-bucket', '--state', 'buckets', '--mapping', 'bucket-pairs',
          '--bind', '1:aws:111111111111:us-east-1')
