# SPDX-License-Identifier: Apache-2.0
"""Run only inside the offline CLI container."""
import json
import subprocess
from pathlib import Path


def review_scenarios(binary, profile, home):
    check_outcomes(binary, home)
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


def check_outcomes(binary, home):
    """Check lower-priority decisions separately from partial coverage."""
    source = {'version': 1, 'provider': 'aws', 'account': '111111111111', 'region': 'us-east-1',
              'collections': [{'type': 'aws_vpc', 'status': 'complete', 'resources': [
                  {'id': 'vpc-11111111', 'ownership': 'account', 'evidence': ['caller-account'],
                   'config': {'tenancy': 'default', 'cidr': '10.0.0.0/16'}}]}]}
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
