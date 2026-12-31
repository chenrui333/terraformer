"""Build one private, offline migration review from a completed JSON report."""

import argparse
import json
import os
import re
from collections import Counter
from datetime import datetime, timezone
from pathlib import Path


# Only recognized vocabulary may leave this process, even in hidden page data.
ROOT = Path(__file__).resolve().parents[2]
CATALOG = ROOT / 'docs' / 'inventory-capabilities.md'
REASONS = set('''
managed handed_over expected_difference shared ready_for_review context_only missing_dependency
insufficient_discovery external unknown_ownership state_not_supplied unsupported
no_observations state_out_of_scope state_only manual_migration duplicate_ownership
review_ownership configuration_not_observed ownership_review unresolved_identity
configuration_drift missing_destination inferred_dependency cycle blocked_dependency
cross_state_conflict other_side_owner unverified_partition unexpected_destination source_review_required
'''.split())
DECISION_STATUS = {'active', 'expired', 'unmatched', 'ambiguous', 'unverified'}
REASONS |= {'policy_' + status for status in DECISION_STATUS}
REASONS |= {'destination_' + reason for reason in REASONS}
STATUS = {'complete', 'denied', 'unavailable', 'incomplete', 'not_collected'}
CLASSIFICATIONS = set('''
retained shared_network shared_database external_controller excluded deferred dual_running manual
'''.split())
EVENTS = set('''
recurring_blocker policy_changed dependencies_changed configuration_changed
freshness_unverified coverage_changed review_findings_changed incomplete_review incomplete_coverage
lineage_unverified new_observation missing_from_complete_scan observation_unavailable incomplete_evidence
mapping_evidence_changed ownership_changed blocker_resolved new_blocker configuration_drift
missing_dependency insufficient_discovery duplicate_ownership cross_state_conflict findings_changed stage_changed
'''.split())
SIDES = ('source', 'destination')


def require(test):
    if not test:
        raise ValueError('Invalid migration review')


def number(value, minimum=1):
    require(type(value) is int and minimum <= value <= 9007199254740991)
    return value


def flag(value):
    require(type(value) is bool)
    return value


def label(value, allowed):
    require(isinstance(value, str))
    return value if value in allowed else 'unrecognized'


def array(value):
    require(isinstance(value, list))
    return value


def reasons(row):
    return [label(reason, REASONS) for reason in array(row['reasons'])]


def parse(text):
    def unique(pairs):
        obj = {}
        for key, value in pairs:
            require(key not in obj)
            obj[key] = value
        return obj

    return json.loads(text, object_pairs_hook=unique)


def completion(report):
    if 'observation' not in report:
        return None
    timestamp = report['observation']['completed_at']
    match = re.fullmatch(r'([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})'
                         r'(?:\.[0-9]{1,9})?(Z|[+-][0-9]{2}:[0-9]{2})', timestamp)
    require(match)
    # Go emits RFC3339Nano; only display whole seconds, including on Python 3.9.
    instant = datetime.strptime(''.join(match.groups()), '%Y-%m-%dT%H:%M:%S%z')
    utc = instant.astimezone(timezone.utc)
    if utc == datetime.min.replace(tzinfo=timezone.utc):
        return None
    return utc.strftime('%Y-%m-%d %H:%M:%S UTC')


def side(report, types):
    nodes, edges, items, ids = [], [], {}, set()
    code = number(report['exit_code'], 0)
    require(code in (0, 2, 3, 5, 6))
    for row in array(report['nodes']):
        node = number(row['number'])
        require(node not in ids)
        ids.add(node)
        item = number(row['source_item']) if 'source_item' in row else None
        if item:
            key = row['type'], item
            require(key not in items)
            items[key] = node
        nodes.append(dict(number=node, item=item,
                          type=label(row['type'], types) if 'type' in row else 'context',
                          ownership=label(row['ownership'], {'account', 'external', 'unknown'}),
                          states=[number(s) for s in array(row['states'])],
                          other_side_states=[number(s) for s in array(row.get('other_side_states', []))],
                          stage=number(row['stage'], 0), cycle=number(row.get('cycle', 0), 0),
                          blocked=flag(row['blocked']), reasons=reasons(row)))
    for row in array(report['edges']):
        start, end = number(row['from']), number(row['to'])
        require(start in ids and end in ids)
        edges.append(dict(start=start, end=end, inferred=flag(row['inferred']),
                          cross=flag(row['cross_account'])))
    coverage = [dict(type=label(c['type'], types), source=label(c['source'], STATUS),
                     destination=label(c['destination'], STATUS)) for c in array(report['coverage'])]
    changes = [label(c['kind'], {'unknown', 'ambiguous', 'drift', 'expected'})
               for c in array(report['changes'])]
    return dict(code=code, completed=completion(report), reasons=reasons(report), nodes=nodes, edges=edges,
                coverage=coverage, changes=changes), items


def progress_summary(diff):
    require(number(diff['version']) == 1)
    code = number(diff['exit_code'], 0)
    require(code in (0, 2, 3))
    counts = Counter()
    for event in array(diff['events']):
        require(event['side'] in SIDES)
        counts[label(event['kind'], EVENTS), event['side']] += 1
    # Continuing blockers are evidence, not changes to the previous review.
    require(any(kind != 'recurring_blocker' for kind, _ in counts) == bool(code))
    return dict(code=code, total=sum(counts.values()),
                events=[[kind, counts[kind, 'source'], counts[kind, 'destination']]
                        for kind in sorted({kind for kind, _ in counts})])


def decisions(report, sides):
    rows = array(report.get('decisions', []))
    if not rows:
        return []
    indexes = [{node['number']: node for node in side['nodes']} for side in sides]
    unattached = Counter()
    for row in rows:
        require(row['side'] in SIDES[:len(sides)])
        side_id = SIDES.index(row['side'])
        classification = label(row['classification'], CLASSIFICATIONS)
        status = label(row['status'], DECISION_STATUS)
        if 'node' in row:
            node = indexes[side_id][number(row['node'])]
            node.setdefault('decisions', []).append([classification, status])
        else:
            unattached[side_id, classification, status] += 1
    return [[*key, count] for key, count in sorted(unattached.items())]


def page(report, progress=None):
    try:
        version = number(report['version'])
        require(version in (1, 2))
        types = set(re.findall(r'^\| `(aws_[a-z0-9_]+)` \|', CATALOG.read_text(encoding='utf-8'), re.M))
        require(types)
        source, left = side(report, types)
        sides, pairs = [source], []
        if version == 2:
            target = report['destination']
            require(number(target['version']) == 1 and 'destination' not in target)
            destination, right = side(target, types)
            sides.append(destination)
            for match in array(report.get('matches', [])):
                kind = match['type']
                pairs.append([left[kind, number(match['source_item'])],
                              right[kind, number(match['destination_item'])]])
        else:
            require('destination' not in report and 'matches' not in report)
        unattached = decisions(report, sides)
        summary = None
        if progress is not None:
            require(version == 2)
            summary = progress_summary(progress)
    except (KeyError, TypeError, OverflowError) as error:
        raise ValueError('Invalid migration review') from error
    data = json.dumps(dict(sides=sides, pairs=pairs, unattached=unattached, progress=summary),
                      separators=(',', ':')).replace('<', r'\u003c')
    # Keep the parts apart: the template is not ASCII, so joining them would
    # store every character of a large report in two bytes.
    start, end = Path(__file__).with_name('review.html').read_text(encoding='utf-8').split('<!--report-->')
    return start, data, end


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('report', type=Path)
    parser.add_argument('output', type=Path)
    parser.add_argument('--progress', type=Path, help='migration-diff JSON for this bilateral review')
    args = parser.parse_args()
    try:
        progress = None
        if args.progress:
            progress = parse(args.progress.read_text(encoding='utf-8'))
            require(isinstance(progress, dict))
        html = page(parse(args.report.read_text(encoding='utf-8')), progress)
        with open(args.output, 'x', encoding='utf-8',
                  opener=lambda path, flags: os.open(path, flags, 0o600)) as out:
            out.writelines(html)
    except FileExistsError:
        parser.error('Choose a new output file.')
    except (ValueError, RecursionError):
        parser.error('Expected a v1 or bilateral v2 review; --progress requires v2 and a v1 migration diff.')
    except OSError:
        parser.error('Cannot read report or write output. Discard any partial output.')


if __name__ == '__main__':
    main()
