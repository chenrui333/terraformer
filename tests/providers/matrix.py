# SPDX-License-Identifier: Apache-2.0
"""Record how far each resource type gets, and compare two such records."""
import argparse
import json
from pathlib import Path

RECORD = Path(__file__).with_name('matrix.json')
STAGES = ('schema', 'built', 'decoded', 'valid', 'refreshed', 'planned', 'unchanged')
# Measured minutes of the state check. Others take less than one.
MINUTES = {'aws': 14, 'azurerm': 1, 'cloudflare': 4, 'datadog': 21, 'gitlab': 1, 'google': 2, 'google-beta': 1.5, 'ibm': 1.5, 'kubernetes': 1, 'launchdarkly': 2, 'okta': 0.7, 'panos': 4}
PARTS = {'aws': 2}
NO_CASE = 'no functional case reads it from an API'


def split(names, count):
    """Spread the providers over runners. A large one has several parts of its types."""
    units = [(name, part, PARTS.get(name, 1)) for name in sorted(names) for part in range(1, PARTS.get(name, 1) + 1)]
    runners, loads = [[] for _ in range(count)], [0] * count
    minutes = {unit: MINUTES.get(unit[0], 0.3) / unit[2] for unit in units}
    for unit in sorted(units, key=lambda unit: (-minutes[unit], unit)):
        index = loads.index(min(loads))
        runners[index].append(unit)
        loads[index] += minutes[unit]
    return [sorted(runner) for runner in runners]


def release(version, connection, types, results, claims):
    """Describe one provider version. A row names only the stages that a type does not pass."""
    rows = {}
    found = {result['type']: result for result in results}
    for kind in sorted(types):
        result = found.get(kind)
        row = dict(result['stages']) if result else dict.fromkeys(STAGES, 'the state check did not finish')
        if claims.get(kind) != 'P':
            row['refreshed'] = NO_CASE
        else:
            row.pop('refreshed', None)
        rows[kind] = {stage: row[stage] for stage in STAGES if stage in row}
        # The report names these blocks and empty values.
        if result and result.get('variants'):
            rows[kind]['untested'] = len(result['variants'])
        if result and result.get('crashes'):
            rows[kind]['crashes'] = result['crashes']
        findings = sorted({describe(part) for part in (result or {}).get('findings') or []})
        if findings:
            rows[kind]['findings'] = findings
    return {'version': version, 'connection': connection, 'types': rows}


def describe(finding):
    """Name a finding. Only planned changes keep their detail: other messages can quote anything."""
    text = f"{finding['check']} {finding.get('path', '')}".strip()
    return f"{text}: {finding['detail']}" if finding['check'] in ('plan', 'default') else text


def dump(matrix):
    """Write one line for each type, so that a change is easy to review."""
    providers = []
    for name, releases in sorted(matrix.items()):
        parts = []
        for role, item in sorted(releases.items()):
            rows = ',\n'.join(f'    {json.dumps(kind)}: {json.dumps(row)}' for kind, row in sorted(item['types'].items()))
            head = {key: item[key] for key in ('version', 'connection')}
            parts.append(f'  {json.dumps(role)}: {json.dumps(head)[:-1]}, "types": {{\n{rows}\n  }}}}')
        providers.append(f'{json.dumps(name)}: {{\n' + ',\n'.join(parts) + '\n}')
    return '{\n' + ',\n'.join(providers) + '\n}\n'


def replaces(text):
    return text.startswith('replace ') or ': replace ' in text


def severity(reason):
    """An untested stage proves nothing, a failed one proves a fault."""
    if reason is None:
        return 0
    if reason.startswith('untested: '):
        return 1
    return 3 if replaces(reason) else 2


def compare(before, after):
    """List what is worse in the second matrix."""
    for name, releases in sorted(before.items()):
        for role, old in sorted(releases.items()):
            new = after.get(name, {}).get(role)
            if new is None:
                yield f'{name} {role}: not in the new matrix'
                continue
            if not old['connection'] and new['connection']:
                yield f"{name} {role}: lost its connection: {new['connection']}"
            for kind, row in sorted(old['types'].items()):
                if kind not in new['types']:
                    yield f'{kind}: not in the new matrix'
                    continue
                yield from (f'{kind}: {problem}' for problem in worse(row, new['types'][kind]))


def worse(old, new):
    told = set()
    for stage in STAGES:
        reason, previous = new.get(stage), old.get(stage)
        if reason in told:  # One reason can end several stages.
            continue
        if severity(reason) == 3 and severity(previous) != 3:
            told.add(reason)
            yield f'new replacement: {reason}'
        elif severity(reason) > severity(previous):
            told.add(reason)
            yield f'{"lost" if previous is None else "worse"} "{stage}": {reason}'
    for crash in sorted(set(new.get('crashes', [])) - set(old.get('crashes', []))):
        yield f'new crash: {crash}'
    if new.get('untested', 0) > old.get('untested', 0):
        yield f"{new['untested']} untested variants instead of {old.get('untested', 0)}"
    for finding in sorted(set(new.get('findings', [])) - set(old.get('findings', []))):
        check = finding.partition(':')[0].split()[0]
        if check in ('plan', 'default'):
            label = 'new replacement' if replaces(finding) else 'new change'
        elif check.startswith('state'):
            label = 'invalid state'
        else:
            label = 'new finding'
        yield f'{label}: {finding}'


def stale(record, report):
    """Compare new results with the record, and write a complete record to the report."""
    old = json.loads(RECORD.read_text())
    new = report / RECORD.name
    new.write_text(dump({**old, **record}))
    problems = list(compare({name: old.get(name, {}) for name in record}, record))
    if problems or new.read_text() != RECORD.read_text():
        problems.append(f'{RECORD.name}: review the changes and replace it with {new}')
    return problems


def summary(matrix):
    """Count with the words of docs/provider-architecture.md, "What the numbers count"."""
    versions = [(name, item['types']) for name, releases in matrix.items() for item in releases.values()]
    unique = {(name, kind) for name, types in versions for kind in types}
    rows = [row for _, types in versions for row in types.values()]
    passed = ', '.join(f'{sum(stage not in row for row in rows)} {stage}' for stage in STAGES)
    untested = sum(row.get('untested', 0) for row in rows)
    return (f'{len(unique)} unique types, {len(rows)} matrix rows, {len(versions)} provider versions. '
            f'Rows that pass each stage: {passed}. {untested} untested variants.')


def main():
    parser = argparse.ArgumentParser(description='Exit 1 if a type is worse in the second matrix.')
    parser.add_argument('before', type=Path)
    parser.add_argument('after', type=Path)
    args = parser.parse_args()
    before, after = (json.loads(path.read_text()) for path in (args.before, args.after))
    print(summary(after))
    if problems := list(compare(before, after)):
        raise SystemExit('\n'.join(problems))


if __name__ == '__main__':
    main()
