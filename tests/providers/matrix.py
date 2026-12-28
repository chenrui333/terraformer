# SPDX-License-Identifier: Apache-2.0
"""Record how far each resource type gets, and compare two such records."""
import argparse
import json
from pathlib import Path

RECORD = Path(__file__).with_name('matrix.json')
STAGES = ('schema', 'built', 'decoded', 'valid', 'refreshed', 'planned', 'unchanged')
NO_CASE = 'no functional case reads it from an API'


def release(version, role, connection, types, results, claims):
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
        findings = sorted({describe(part) for part in (result or {}).get('findings') or []})
        if findings:
            rows[kind]['findings'] = findings
    return {role: {'version': version, 'connection': connection, 'types': rows}}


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
    return 'replace ' in text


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
    told = None
    for stage in STAGES:
        reason, previous = new.get(stage), old.get(stage)
        if reason in (None, told):  # One reason can end several stages.
            continue
        if stage == 'unchanged' and replaces(reason) and not replaces(previous or ''):
            yield f'new replacement: {reason}'
        elif previous is None:
            yield f'lost "{stage}": {reason}'
            told = reason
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
    counts = dict.fromkeys(STAGES, 0)
    total = 0
    for releases in matrix.values():
        for item in releases.values():
            total += len(item['types'])
            for row in item['types'].values():
                for stage in STAGES:
                    counts[stage] += stage not in row
    return f'{total} types: ' + ', '.join(f'{counts[stage]} {stage}' for stage in STAGES)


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
