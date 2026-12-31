# SPDX-License-Identifier: Apache-2.0
"""Record how far each resource type gets, and compare two such records."""
import argparse
from collections import Counter
import json
from pathlib import Path

RECORD = Path(__file__).with_name('matrix.json')
STAGES = ('schema', 'built', 'decoded', 'valid', 'refreshed', 'planned', 'unchanged')
# Measured minutes of the state check. Others take less than one.
MINUTES = {('aws', 1): 7.7, ('aws', 2): 15.6, 'azurerm': 1.1, 'cloudflare': 1.6, 'datadog': 16, 'fastly': 0.7, 'gitlab': 1.5, 'google': 2.4, 'google-beta': 2.8, 'ibm': 1.5, 'kubernetes': 4.4, 'launchdarkly': 1.7, 'linode': 0.9, 'myrasec': 0.4, 'okta': 0.6, 'panos': 5, 'tencentcloud': 0.8}
PARTS = {'aws': 2}  # the parts have their own minutes
NO_CASE = 'no functional case reads it from an API'
# Why a row is not planned. The check has evidence for each cause, otherwise it is unknown. The first one belongs to the reason of that stage.
CAUSES = {
    'discovery': 'only discovery knows a part of the configuration',
    'limit': 'the check stops after a fixed number of calls',
    'value': 'the provider refuses the value of one argument',
    'validation': 'the provider names arguments that do not go together',
    'write-only': 'the provider refuses a write-only argument',
    'dynamic': 'the provider refuses an argument without a fixed type',
    'reference': 'the configuration refers to another object',
    'api': 'the provider names a missing connection',
    'crash': 'the plugin stops',
    'timeout': 'the plugin or a hook does not answer',
    'hook': 'a hook of Terraformer crashes',
    'dropped': 'the provider plans a state without the block',
    'old-sdk': 'the old plugin SDK changes its own plan',
    'unstable': 'a newer provider changes its own plan',
    'excluded': 'the service reports that it leaves the object out',
    'refusal': 'a hook reports an error, so an import fails for this object',
    'finding': 'the provider refuses or changes the files of Terraformer',
    'unfinished': 'the check has no result',
    'unknown': 'the check has only the recorded reason',
}


def split(names, count):
    """Spread the providers over runners. A large one has several parts of its types."""
    units = [(name, part, PARTS.get(name, 1)) for name in sorted(names) for part in range(1, PARTS.get(name, 1) + 1)]
    runners, loads = [[] for _ in range(count)], [0] * count
    minutes = {unit: MINUTES.get(unit[:2], MINUTES.get(unit[0], 0.1)) for unit in units}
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
        if 'planned' in row:
            rows[kind]['causes'] = result.get('causes') if result else ['unfinished']
            if not rows[kind]['causes']:
                raise ValueError(f'{kind}: the report has no cause')
        # Discovery writes these arguments, and the check took their values from the state.
        if result and result.get('assumed'):
            rows[kind]['assumed'] = result['assumed']
        # The report names these blocks and empty values.
        if result and result.get('variants'):
            rows[kind]['untested'] = len(result['variants'])
        # The provider accepts neither configuration for these empty values, or changes the object with each.
        refused = sorted({part['path'] for part in (result or {}).get('variants') or [] if part['detail'] == 'the provider accepts no configuration'})
        for field, paths in (('refused', refused), ('unkept', (result or {}).get('unkept'))):
            if paths:
                rows[kind][field] = paths
        # A service leaves out an object with one of these on purpose.
        if result and result.get('excluded'):
            rows[kind]['excluded'] = len(result['excluded'])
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
    for field in ('untested', 'excluded'):
        if new.get(field, 0) > old.get(field, 0):
            yield f"{new[field]} {field} variants instead of {old.get(field, 0)}"
    for field in ('refused', 'unkept'):
        if paths := sorted(set(new.get(field, [])) - set(old.get(field, []))):
            yield f"new {field} values: {', '.join(paths)}"
    if proven(old) and not proven(new) and 'planned' not in new:
        yield f"planned only with values from the state: {', '.join(new['assumed'])}"
    for finding in sorted(set(new.get('findings', [])) - set(old.get('findings', []))):
        check = finding.partition(':')[0].split()[0]
        if check in ('plan', 'default'):
            label = 'new replacement' if replaces(finding) else 'new change'
        elif check.startswith('state'):
            label = 'invalid state'
        else:
            label = 'new finding'
        yield f'{label}: {finding}'


def proven(row):
    """A plan proves the files of an import only if no value of discovery came from the state."""
    return 'planned' not in row and 'assumed' not in row


def stale(record, report):
    """Compare new results with the record, and write a complete record to the report."""
    old = json.loads(RECORD.read_text())
    new = report / RECORD.name
    new.write_text(dump({**old, **record}))
    problems = list(compare({name: old.get(name, {}) for name in record}, record))
    if problems or new.read_text() != RECORD.read_text():
        problems.append(f'{RECORD.name}: review the changes and replace it with {new}')
    return problems


def table(matrix):
    """Count the types that are not planned, by provider and by their first cause."""
    counts = {name: Counter(row['causes'][0] for item in releases.values() for row in item['types'].values() if 'planned' in row)
              for name, releases in matrix.items()}
    total = sum(counts.values(), Counter())
    causes = [cause for cause in CAUSES if total[cause]]
    guessed = {name: sum('planned' not in row and not proven(row) for item in releases.values() for row in item['types'].values()) for name, releases in matrix.items()}
    yield '| Provider | Rows | Proven | Assumed | Not planned | ' + ' | '.join(f'`{cause}`' for cause in causes) + ' |'
    yield '|---|' + '--:|' * (len(causes) + 4)
    rows = {name: sum(len(item['types']) for item in releases.values()) for name, releases in matrix.items()}
    for name in sorted(matrix, key=lambda name: (-counts[name].total(), name)):
        if counts[name] or guessed[name]:
            left = counts[name].total()
            yield f'| `{name}` | {rows[name]} | {rows[name] - guessed[name] - left} | {guessed[name]} | {left} | ' + ' | '.join(str(counts[name][cause] or '') for cause in causes) + ' |'
    every, some, left = sum(rows.values()), sum(guessed.values()), total.total()
    yield f'| All | {every} | {every - some - left} | {some} | {left} | ' + ' | '.join(str(total[cause]) for cause in causes) + ' |'


def summary(matrix):
    """Count with the words of docs/provider-architecture.md, "What the numbers count"."""
    versions = [(name, item['types']) for name, releases in matrix.items() for item in releases.values()]
    unique = {(name, kind) for name, types in versions for kind in types}
    rows = [row for _, types in versions for row in types.values()]
    # A plan with values from the state proves nothing about discovery, so it does not count.
    after = STAGES[STAGES.index('planned'):]
    passed = ', '.join(f'{sum(stage not in row and (stage not in after or proven(row)) for row in rows)} {stage}' for stage in STAGES)
    untested = sum(row.get('untested', 0) for row in rows)
    assumed = sum('planned' not in row and 'assumed' in row for row in rows)
    return (f'{len(unique)} unique types, {len(rows)} matrix rows, {len(versions)} provider versions. '
            f'Rows that pass each stage: {passed}. {untested} untested variants. '
            f'Not counted: {assumed} rows that are planned only with values from the state.')


def main():
    parser = argparse.ArgumentParser(description='Exit 1 if a type is worse in the second matrix. With one matrix, print why its types are not planned.')
    parser.add_argument('before', type=Path)
    parser.add_argument('after', type=Path, nargs='?')
    args = parser.parse_args()
    before, after = (json.loads(path.read_text()) for path in (args.before, args.after or args.before))
    print(summary(after))
    if not args.after:
        print(*table(after), sep='\n')
    if problems := list(compare(before, after)):
        raise SystemExit('\n'.join(problems))


if __name__ == '__main__':
    main()
