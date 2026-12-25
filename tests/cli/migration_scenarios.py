# SPDX-License-Identifier: Apache-2.0
"""Run only inside the offline CLI container."""
import json
import subprocess
from pathlib import Path


def review_scenarios(binary, profile, home):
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
        assert 'outcome: 3' in run(code, detailed, '--format', 'summary')
        run(1, '--impact', 'unknown', failure=True)
        target = next(n for n in nodes.values() if n['dependents'])
        result = json.loads(run(code, detailed, '--impact', target['key']))
        assert result['impact_root'] == target['number']
        assert len(result['impact']) >= target['dependents']
        assert target['number'] not in result['impact']
        print(f'{profile}: {scenario}: {len(nodes)} nodes, {len(report["edges"])} edges, exit {code}')
