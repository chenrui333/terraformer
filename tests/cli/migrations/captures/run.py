# SPDX-License-Identifier: Apache-2.0
"""Replay successive synthetic captures through the compiled CLI; never execute a migration.

  run.py BINARY            check every scenario and docs/migration-walkthroughs.md
  run.py --write FOLDER    write the captures for the walkthroughs
"""
import json
import os
import re
import subprocess
import sys
import tempfile
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from builder import SIDES, load, other, write


ROOT = Path(__file__).resolve().parents[4]
RENDERER = ROOT / 'tools/migration-html/render.py'
WALKTHROUGHS = ROOT / 'docs/migration-walkthroughs.md'
SCENARIOS = sorted(Path(__file__).parent.glob('*.json'))
GATES = ('new-blockers', 'blockers', 'ownership-conflicts', 'incomplete-evidence', 'stale-evidence', 'drift', 'unreviewed-changes')
# Everything else in a node's reasons holds it back.
INFORMATIONAL = {'managed', 'handed_over', 'shared', 'expected_difference', 'context_only', 'ready_for_review'}


def folder_for(capture, number, root):
    return root / f'{number}-{capture.name}'


def check_nodes(capture, side, rows, label):
    """Compare one rendering, as {number: (type, states, reasons)}, with the scenario."""
    keys, _, primary = capture.graph(side)
    assert sorted(rows) == list(range(1, len(keys) + 1)), (label, len(rows), len(keys))
    for number, key in enumerate(keys, 1):
        kind, states, reasons = rows[number]
        if key not in primary:
            assert not states and 'context_only' in reasons and 'managed' not in reasons, (label, key, reasons)
            continue
        name = primary[key]
        blocking = set(reasons) - INFORMATIONAL
        expected = capture.blocked.get(f'{side}.{name}', set())
        assert blocking == expected, (label, name, 'unexpected', blocking - expected, 'missing', expected - blocking)
        assert kind == capture.objects[name]['type'], (label, name, kind)
        assert states == capture.owners(side, name)[0], (label, name, states)
        assert ('ready_for_review' in reasons) == (capture.step['review'] == 0), (label, name)


def check_review(capture, report, label):
    names = {f'{side}.{n}' for side in SIDES for n in capture.rows(side)}
    assert set(capture.blocked) <= names, (label, 'expectation names an unobserved object')
    assert report['version'] == 2 and report['exit_code'] == capture.step['review'], label
    assert set(capture.step.get('report', [])) <= set(report['reasons']), (label, report['reasons'])
    for side, view in zip(SIDES, (report, report['destination'])):
        keys, edges, primary = capture.graph(side)
        check_nodes(capture, side, {n['number']: (n.get('type', ''), n['states'], n['reasons'])
                                    for n in view['nodes']}, (label, side, 'json'))
        for node in view['nodes']:
            key = keys[node['number'] - 1]
            assert node.get('key', key) == key, (label, node)
            if key in primary:
                assert node['blocked'] == (f'{side}.{primary[key]}' in capture.blocked), (label, node)
                assert node.get('other_side_states', []) == capture.owners(side, primary[key])[1], (label, node)
        actual = {(keys[e['from'] - 1], keys[e['to'] - 1], e['inferred'], e['cross_account']) for e in view['edges']}
        assert actual == edges, (label, side, 'unexpected', actual - edges, 'missing', edges - actual)
    assert {c['type']: (c['source'], c['destination']) for c in report['coverage']} == \
        {kind: tuple(capture.status(side, kind) for side in SIDES) for kind in capture.types}, label
    decisions = Counter((d['side'], d.get('node'), d['classification'], d['status'])
                        for d in report.get('decisions', []))
    expected = Counter()
    for d in capture.step.get('policy', []):
        side, name = d['on'].split('.')
        node = capture.graph(side)[0].index(capture.key(side, name)) + 1 if name in capture.rows(side) else None
        expected[side, node, d['as'], d['status']] += 1
    assert decisions == expected, (label, decisions)


def check_markdown(capture, text, label):
    assert text.startswith('# Migration review\nReview only.') and f'outcome: {capture.step["review"]};' in text, label
    parts = text.split('\nDestination ownership and dependencies:\n')
    assert len(parts) == 2 and '\n## Source\n' in parts[0], label
    for side, part in zip(SIDES, parts):
        rows = {}
        for line in re.findall(r'^\| [0-9].*\|$', part, re.M):
            number, kind, _, _, _, _, states, reasons = (cell.strip() for cell in line.strip('|').split('|'))
            rows[int(number)] = kind, [int(n) for n in states.strip('[]').split()], reasons.split(', ')
        check_nodes(capture, side, rows, (label, side, 'markdown'))
    lines = re.findall(r'^- Decision: (\w+) (\w+) \((\w+)\)', parts[0], re.M)
    assert Counter(lines) == Counter((d['on'].split('.')[0], d['as'], d['status'])
                                     for d in capture.step.get('policy', [])), (label, lines)


def check_html(capture, review, progress, label):
    page = review.with_suffix('.html')
    args = [sys.executable, '-B', RENDERER, review, page]
    if progress:
        args += ['--progress', review.with_name('progress.json')]
    subprocess.run(args, check=True, timeout=20)
    text = page.read_text(encoding='utf-8')
    assert not (leaks := [w for w in capture.secrets() if w in text]), (label, leaks)
    payload = text.split('id="data">')[1].split('</script>')[0]
    assert 'unrecognized' not in payload, label
    data = json.loads(payload)
    assert data['sides'][0]['code'] == capture.step['review'], label
    for side, view in zip(SIDES, data['sides']):
        assert view['completed'] == f'2026-04-{capture.sides[side]["day"]:02d} 10:05:00 UTC', label
        check_nodes(capture, side, {n['number']: ('' if n['type'] == 'context' else n['type'], n['states'], n['reasons'])
                                    for n in view['nodes']}, (label, side, 'html'))
    if progress:
        assert data['progress']['code'] == capture.step['diff'], label
        assert {kind: counts for kind, *counts in data['progress']['events']} == \
            {kind: [sum(e['side'] == s and e['kind'] == kind for e in progress['events']) for s in SIDES]
             for kind in {e['kind'] for e in progress['events']}}, label


def check_progress(before, after, progress, label):
    """Derive object transitions from the two captures, not from their reviews."""
    actual = set()
    for event in progress['events']:
        target = event['side']
        if 'key' in event:
            name = {after.key(target, n): n for c in (before, after) for n in c.rows(target)}[event['key']]
            assert event['type'] == after.objects[name]['type'], (label, event)
            target += '.' + name
        actual.add(f'{target}:{event["kind"]}')
    expected = set()
    for side in SIDES:
        old, new = set(before.rows(side)), set(after.rows(side))
        stale = after.sides[side]['day'] <= before.sides[side]['day']
        if stale:
            expected.add(f'{side}:freshness_unverified')
        if after.incomplete(side):
            expected.add(f'{side}:incomplete_coverage')
        if any(before.status(side, kind) != after.status(side, kind) for kind in after.types):
            expected.add(f'{side}:coverage_changed')
        expected.update(f'{side}.{n}:new_observation' for n in new - old)
        for name in old - new:
            # Another account can stop sharing its resource, and still have it.
            known = after.objects[name]
            proven = not stale and 'owner' not in known and after.status(side, known['type']) == 'complete'
            expected.add(f'{side}.{name}:' + ('missing_from_complete_scan' if proven else 'observation_unavailable'))
        for target in (f'{side}.{n}' for n in old & new):
            if target in after.blocked:
                expected.add(target + (':recurring_blocker' if target in before.blocked else ':new_blocker'))
    derived = {'freshness_unverified', 'incomplete_coverage', 'coverage_changed', 'new_observation',
               'missing_from_complete_scan', 'observation_unavailable', 'recurring_blocker', 'new_blocker'}
    transitions = {e for e in actual if e.split(':')[1] in derived}
    assert transitions == expected, (label, 'unexpected', transitions - expected, 'missing', expected - transitions)
    assert set(after.step.get('events', [])) <= actual, (label, set(after.step['events']) - actual)
    assert not set(after.step.get('absent_events', [])) & actual, label


def check_assess(capture, verdict, code, label):
    """Compare the verdict with the scenario, never with the review it condenses."""
    expected = capture.step['assess']
    assert (verdict['readiness'], verdict['change']) == (expected['readiness'], expected['change']), (label, verdict)
    results = {name: 'fail' for name in expected.get('fail', '').split()}
    results.update({name: 'not_evaluable' for name in expected.get('not_evaluable', '').split()})
    gates = {gate['name']: gate['result'] for gate in verdict['gates']}
    assert results.keys() <= gates.keys() <= set(GATES), (label, gates)
    assert gates == {name: results.get(name, 'pass') for name in gates}, (label, gates, results)
    assert code == (7 if results else 0), (label, code)
    # Neither weak evidence nor a remaining blocker can look ready for review.
    if any(capture.incomplete(side) for side in SIDES) or len({capture.sides[side]['day'] for side in SIDES}) > 1:
        assert verdict['readiness'] == 'incomplete', label
    # An active decision is listed, but blocks nothing by itself.
    actual = {}
    for item in verdict['blockers']['items']:
        if 'node' in item:
            key = capture.graph(item['side'])[0][item['node'] - 1]
            name = capture.graph(item['side'])[2][key]
            assert item['type'] == capture.objects[name]['type'], (label, item)
            actual[f'{item["side"]}.{name}'] = set(item['reasons'])
    blocked = {name: reasons - {'policy_active'} for name, reasons in capture.blocked.items()}
    assert actual == {name: reasons for name, reasons in blocked.items() if reasons}, (label, actual)
    assert len(verdict['decisions']) == len(capture.step.get('policy', [])), label


def check_plan(capture, plan, label):
    """Compare the plan with the scenario, by name. It states each list that is not empty."""
    names = {}
    for side in SIDES:
        keys, _, primary = capture.graph(side)
        named = {capture.key(side, n): n for n in capture.sides[side]['observed']} | primary
        # A missing prerequisite can be a resource of the other side.
        named.update({k: v for k, v in ((capture.key(other(side), n), f'@{other(side)}.{n}')
                                        for n in capture.sides[other(side)]['observed']) if k not in named})
        names[side] = {number: named.get(key, 'unknown') for number, key in enumerate(keys, 1)}
    source = names['source']
    rows = {source[r['node']]: r for r in plan['resources']}
    assert rows.keys() == set(capture.rows('source')), label

    def listed(chosen):
        return ' '.join(name for name in capture.sides['source']['observed'] if name in chosen)

    actual = {
        'waves': [listed({n for n, r in rows.items() if r.get('wave') == w['wave']}) for w in plan['waves']],
        **{status: listed({n for n, r in rows.items() if r['status'] == status})
           for status in ('destination_owned', 'stays', 'external')},
        'shared': listed({n for n, r in rows.items() if r.get('shared')}),
        'groups': [listed({n for n, r in rows.items() if r.get('group') == g['group']}) for g in plan['groups']],
        'together': [listed({source[n] for n in t['nodes']}) for t in plan['move_together']],
        'inferred': [f'{source[d["from"]]} > {source[d["to"]]}: {d["if_confirmed"]}' for d in plan['inferred_dependencies']],
        'other_inferred': [f'{d.get("from_type")} > {d.get("to_type")} ({d["count"]})' for d in plan['other_inferred_dependencies']],
        **{field: {n: ' '.join(rows[n][field]) for n in capture.sides['source']['observed'] if rows.get(n, {}).get(field)}
           for field in ('manual_coordination', 'retirement_blockers')},
        **{field: [f'{d["side"]}: {d.get("from_type")} > {d.get("to_type")}: {d["kind"]}'
                   + (', cross-account' if d['cross_account'] else '') + f' ({d["count"]})' for d in plan[f'{field}_dependencies']]
           for field in ('verified_boundary', 'inferred_boundary')},
        'ownership_changes': [f'{c["side"]}.{names[c["side"]][c["node"]]}: {c["before"]} > {c["after"]}'
                              for c in plan['ownership_changes'] or []],
    }
    actual = {field: value for field, value in actual.items() if value}
    if 'reviews' in capture.step['plan']:
        actual['reviews'] = ' '.join(g['review'] for g in plan['groups'])
    if os.environ.get('PRINT_PLANS'):
        print(label, json.dumps(actual, indent=1))
    assert actual == capture.step['plan'], (label, 'expected', capture.step['plan'], 'got', actual)
    keys, edges, _ = capture.graph('source')
    waves = {keys[r['node'] - 1]: (r['wave'], r.get('set')) for r in plan['resources'] if 'wave' in r}
    for start, end, inferred, _ in edges:
        # Only a set that moves together shares a wave with its own prerequisites.
        if not inferred and start in waves and end in waves and start != end:
            together = waves[start][1] and waves[start][1] == waves[end][1]
            assert waves[start][0] > waves[end][0] or together, (label, start, end)
    now, before = plan['now'], plan['before']
    assert now['resources'] == len(rows) and now['remaining'] == sum('wave' in r for r in rows.values()), (label, now)
    assert now['retirement_blocked'] == len(actual.get('retirement_blockers', {})), (label, now)
    return now, before


def check_series(captures, series, label):
    """Follow every finding through all captures. The scenario, not a report, says when it was there."""
    last, count = captures[-1], len(captures)
    assert [r['review'] for r in series['reviews']] == list(range(1, count + 1)), label

    def days(capture):
        return [capture.sides[side]['day'] for side in SIDES]

    reported = {}
    for number, capture in enumerate(captures, 1):
        for target, reasons in capture.blocked.items():
            for reason in reasons - {'policy_active'}:
                reported.setdefault(f'{target}:{reason}', []).append(number)
    names = {f'{side}.{capture.key(side, n)}': f'{side}.{n}' for side in SIDES for capture in captures for n in capture.rows(side)}
    found, absent = {}, {}
    for f in series['findings']:
        target = names.get(f'{f["side"]}.{f["key"]}') if f.get('key') else f['side']
        if target is None:
            continue  # a dependency-only resource
        finding = f'{target}:{f["reason"]}'
        if target in SIDES:
            assert f['last_review'] <= count, (label, f)
        else:
            assert (f['first_review'], f['last_review']) == (reported[finding][0], reported[finding][-1]), (label, f, reported[finding])
            found[finding] = f
        present = f['last_review'] == count
        assert present == (f['state'] in ('new', 'recurring', 'returned')), (label, f)
        if f['state'] == 'new':
            assert f['first_review'] == count, (label, f)
        if not present or f['state'] == 'returned':
            absent.setdefault(f['state'], []).append(finding)
        if f.get('source_gone'):
            absent.setdefault('source_gone', []).append(finding)
        if f['state'] in ('solved', 'accepted', 'resource_gone'):
            # Neither an old scan nor a gap can solve anything.
            before = captures[f['last_review'] - 1]
            side, name = (target + '.').split('.')[:2]
            assert last.sides[side]['day'] > before.sides[side]['day'], (label, f)
            if f['state'] != 'resource_gone':
                assert all(new > old for new, old in zip(days(last), days(before))), (label, f)
            if name:
                assert last.status(side, last.objects[name]['type']) == 'complete', (label, f)
    assert found.keys() == reported.keys(), (label, 'missing', reported.keys() - found.keys(), 'extra', found.keys() - reported.keys())
    disappeared = Counter()
    for side in SIDES:
        for name in {n for capture in captures[:-1] for n in capture.rows(side)} - set(last.rows(side)):
            seen = max((c for c in captures[:-1] if name in c.rows(side)), key=captures.index)
            kind, own = last.objects[name]['type'], 'owner' not in last.objects[name]
            disappeared[side, kind, own and last.status(side, kind) == 'complete' and last.sides[side]['day'] > seen.sides[side]['day']] += 1
    assert {(d['side'], d['type'], d['proven']): d['count'] for d in series['disappeared_resources']} == disappeared, label
    actual = {state: sorted(findings) for state, findings in absent.items()}
    if os.environ.get('PRINT_PLANS'):
        print(label, 'progress', json.dumps({state: ' '.join(findings) for state, findings in sorted(actual.items())}, indent=1))
    if 'progress' in last.step:
        expected = {state: sorted(findings.split()) for state, findings in last.step['progress'].items()}
        assert actual == expected, (label, 'expected', expected, 'got', actual)


def replay(binary, path, root):
    root.mkdir()

    def run(args, code, cwd, secrets=(), message=None):
        p = subprocess.run([binary, *args], cwd=cwd, env={'HOME': str(root)}, stdin=subprocess.DEVNULL,
                           capture_output=True, text=True, timeout=20)
        assert p.returncode == code, (label, args, code, p.returncode, p.stderr, p.stdout[:600])
        assert not (leaks := [w for w in secrets if w in p.stdout + p.stderr]), (label, leaks)
        if message:
            assert not p.stdout and message in p.stderr, (label, p.stderr)
        else:
            assert not p.stderr and p.stdout, (label, p.stderr)
        return p.stdout

    def assess(capture, folder, baseline, label):
        gates = [g for g in GATES if baseline or g not in ('new-blockers', 'unreviewed-changes')]
        if baseline:
            manifest = json.loads((folder / 'assess.json').read_text())
            older = [os.path.relpath(p.with_name('assess-private.json'), folder) for _, p in series[:-2]]
            write(folder / 'assess.json', {**manifest, 'previous': os.path.relpath(baseline, folder), **({'history': older} if older else {})})
        last = max(capture.sides[side]['day'] for side in SIDES)
        args = ['assess', '--manifest', 'assess.json', '--as-of', f'2026-04-{last:02d}T12:00:00Z', '--max-age', '24h',
                '--fail-on', ','.join(gates)]
        expected = capture.step['assess']
        code = 7 if expected.keys() & {'fail', 'not_evaluable'} else 0
        text = run([*args, '--resources', '--private-report', 'assess-private.json'], code, folder, capture.secrets())
        verdict = json.loads(text)
        check_assess(capture, verdict, code, label)
        assert (verdict['progress'] is None) == (baseline is None), label
        if len(series) > 2:
            diff = ['migration-diff', *(a for _, p in series[:-1] for a in ('--before', p)), '--after', series[-1][1]]
            private = json.loads(run([*diff, '--show-identities'], 0, folder))
            check_series([c for c, _ in series], private['series'], label)
            public = json.loads(run(diff, 0, folder, capture.secrets()))
            for f in private['series']['findings']:
                f.pop('key', None)
            assert public['series'] == private['series'], label
            if capture.step['assess']['readiness'] != 'incomplete':
                # The same reviews without a context that an inventory alone can show.
                # A manifest also lists context scans that are empty by now. Without it, they look lost.
                rows = zip(verdict['progress']['findings'], public['series']['findings'])
                assert not (differ := [(a, b) for a, b in rows if a != b and b['state'] != 'unverified']), (label, differ)
            run([*diff[:-1], series[0][1]], 1, folder, capture.secrets(), 'has an older scan than review')
        if 'plan' in capture.step:
            nonlocal tally
            now, before = check_plan(capture, verdict['plan'], label)
            assert before == (tally if baseline else None), (label, before, tally)
            tally = now
        # The private report is the same review, so the next capture can build on either.
        assert json.loads((folder / 'assess-private.json').read_text()) == json.loads((folder / 'review.json').read_text()), label
        assert (folder / 'assess-private.json').stat().st_mode & 0o777 == 0o600, label
        page = run([*args, '--format', 'html'], code, folder, capture.secrets())
        assert page.startswith('<!doctype html>') and page.endswith('</html>\n'), label
        text = run([*args, '--format', 'markdown'], code, folder, capture.secrets())
        assert f'**Readiness: {expected["readiness"]}. Change since the previous review: {expected["change"]}.**' in text, label

    detailed, private = ['--detailed-exitcode'], ['--show-identities']
    previous = review = tally = None
    series = []
    for number, capture in enumerate(load(path), 1):
        step, label = capture.step, f'{path.stem}: {capture.name}'
        folder = folder_for(capture, number, root)
        args = ['migration-review', *capture.write(folder)]
        if 'error' in step:
            # A rejected input produces no report in any mode.
            run(args + detailed, step['review'], folder, capture.secrets(), step['error'])
            run(args + detailed + private, step['review'], folder, capture.secrets(), step['error'])
            run(['assess', '--manifest', 'assess.json', '--private-report', 'assess-private.json'], 1, folder,
                capture.secrets(), step['error'])
            assert not (folder / 'assess-private.json').exists(), label
            print(label, 'rejected', step['review'])
            continue
        # Neither missing coverage nor an old scan can look finished.
        if any(capture.incomplete(side) for side in SIDES):
            assert step['review'] == 3, label
        report = json.loads(run(args + detailed + private, step['review'], folder))
        write(folder / 'review.json', report)
        check_review(capture, report, label)
        redacted = run(args, 0, folder, capture.secrets())
        check_review(capture, json.loads(redacted), label)
        check_markdown(capture, run([*args, '--format', 'markdown', *detailed], step['review'], folder, capture.secrets()), label)
        progress = None
        if previous:
            if any(capture.sides[s]['day'] <= previous.sides[s]['day'] for s in SIDES):
                assert step['diff'] == 3, label
            diff = ['migration-diff', '--before', review, '--after', 'review.json']
            events = json.loads(run(diff + detailed + private, step['diff'], folder))
            check_progress(previous, capture, events, label)
            public = run(diff, 0, folder, capture.secrets())
            progress = json.loads(public)
            assert progress['exit_code'] == step['diff'], label
            for event in events['events']:
                event.pop('key', None)
            assert events == progress, label
            write(folder / 'progress.json', progress)
        check_html(capture, folder / 'review.json', progress, label)
        # A list that is out of order is rejected, so start again after an old copy.
        if series and any(capture.sides[s]['day'] < series[-1][0].sides[s]['day'] for s in SIDES):
            series = []
        series.append((capture, folder / 'review.json'))
        assess(capture, folder, previous and review.with_name('assess-private.json'), label)
        previous, review = capture, folder / 'review.json'
        print(label, 'review', step['review'], 'diff', step.get('diff', '-'))


def write_captures(root):
    for path in SCENARIOS:
        (root / path.stem).mkdir(mode=0o700)
        for number, capture in enumerate(load(path), 1):
            capture.write(folder_for(capture, number, root / path.stem))


def walk(binary, work):
    """Run every documented command in one bash session, as an operator would."""
    text = WALKTHROUGHS.read_text(encoding='utf-8')
    blocks = re.findall(r'(?:exit \*\*([0-9])\*\*[^\n]*\n+)?```sh\n(.*?)^```$', text, re.M | re.S)
    assert blocks and text.count('```sh\n') == len(blocks)
    tools = work / 'bin'
    tools.mkdir()
    (tools / 'terraformer').symlink_to(binary)
    (tools / 'python3').symlink_to(sys.executable)
    script = ''.join(f'{block}printf "%s\\n" "$?" >> "$HOME/codes"\n' for _, block in blocks)
    # One TMPDIR keeps mktemp output inside the folder this test removes.
    p = subprocess.run(['bash', '-c', script], cwd=ROOT, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=60,
                       env={'HOME': str(work), 'TMPDIR': str(work), 'PATH': f'{tools}{os.pathsep}{os.environ["PATH"]}'})
    assert not p.stderr, p.stderr
    codes = (work / 'codes').read_text().split()
    documented = [code or '0' for code, _ in blocks]
    assert codes == documented, [(b[1], want, got) for b, want, got in zip(blocks, documented, codes) if want != got]
    secrets = set().union(*(c.secrets() for path in SCENARIOS for c in load(path)))
    assert not (leaks := [w for w in secrets if w in p.stdout]), leaks
    for path in SCENARIOS:
        assert f'{path.stem}/' in text, ('undocumented scenario', path.stem)
    print('walkthroughs:', len(blocks), 'blocks')


if __name__ == '__main__':
    os.umask(0o077)
    if sys.argv[1] == '--write':
        write_captures(Path(sys.argv[2]))
    else:
        executable = Path(sys.argv[1]).resolve()
        only = set(sys.argv[2:])
        with tempfile.TemporaryDirectory() as temporary:
            # Each scenario has its own folder and only waits on child processes.
            with ThreadPoolExecutor(max_workers=4) as pool:
                list(pool.map(lambda path: replay(executable, path, Path(temporary) / path.stem),
                              [path for path in SCENARIOS if not only or path.stem in only]))
            if not only:
                walk(executable, Path(temporary))
