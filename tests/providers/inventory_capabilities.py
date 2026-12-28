# SPDX-License-Identifier: Apache-2.0
"""Render the AWS inventory matrix from compiled registries and qualification evidence."""
import json
import os
from pathlib import Path
import subprocess
import tempfile

import functional
from qualify import PINS, isolation, version_for_case

ROOT = Path(__file__).resolve().parents[2]
COLUMNS = ('Offline', 'Full', 'Core', 'Empty', 'Compare', 'Drift fields', 'Match',
           'Import proposal', 'Move proposal', 'Importer', 'Plan fixture')


def go_json(package, *args, tags=''):
    """Build a tool, which can contain a cloud SDK, and run it without a network."""
    with tempfile.TemporaryDirectory() as work:
        subprocess.run(['go', 'build', f'-tags={tags}', '-o', work + '/tool', package], cwd=ROOT, check=True,
                       env=os.environ | {'GOOS': 'linux', 'CGO_ENABLED': '0'})
        done = isolation.container(['sh', '-ec', 'cd /src; exec /work/tool "$@"', 'tool', *args], [f'{work}:/work', f'{ROOT}:/src'],
                                   stdout=subprocess.PIPE)
        done.check_returncode()
        return json.loads(done.stdout)


def plan_types(pin):
    # Only primary-version evidence belongs under this table's version heading.
    fixtures = set()
    for case in functional.select(['aws']):
        if version_for_case(pin, case) == pin['version']:
            fixtures.update(functional.fixture(case)['expected'])
    claimed = {kind for kind, level in pin['families'].items() if level == 'P'}
    if missing := claimed - fixtures:
        raise ValueError(f'no primary-version plan fixture: {sorted(missing)}')
    return claimed


def proposal_types():
    """Types whose import and moved blocks a functional case plans."""
    imports, moves = set(), set()
    for case in functional.select(['aws']):
        fixture = functional.fixture(case)
        kinds = {kind for kind, _ in fixture.get('adopt', {})}
        moves |= kinds
        imports |= kinds.difference(fixture.get('adopt_moves_only', []))
    return imports, moves


def check_proposals(rows, planned, withheld, not_importable):
    """Every proposal needs a planned block, and every other type a reason that holds."""
    column = {name: COLUMNS.index(name) for name in ('Import proposal', 'Move proposal', 'Plan fixture')}
    for name, kinds in zip(('Import proposal', 'Move proposal'), planned):
        offered = {kind for kind, row in rows.items() if row[column[name]]}
        if offered != kinds:
            raise ValueError(f'{name} without its own functional plan: {sorted(offered ^ kinds)}')
    for kind, row in rows.items():
        reasons = withheld.get(kind, {}).get('import', [])
        if row[column['Import proposal']] == bool(reasons):
            raise ValueError(f'proposal does not match its reasons: {kind}')
        if ('missing_fixture' in reasons) != (not row[column['Plan fixture']]):
            raise ValueError(f'stale fixture reason: {kind}')
        if ('no_importer' in reasons) != (kind in not_importable):
            raise ValueError(f'stale importer reason: {kind}')


def matrix(full, core, gap, plans):
    if not full or full.keys() != core.keys():
        raise ValueError('missing or inconsistent offline catalog')
    implemented = {entry['resource'] for entry in gap['terraformer_resources']}
    documented = {entry['resource'] for entry in gap['docs_resources']}
    if not implemented or not documented:
        raise ValueError('missing AWS importer evidence')
    rows = {}
    for kind, row in sorted(full.items()):
        small = core[kind]
        for evidence in (row, small):
            count = evidence.get('DriftFields')
            if type(count) is not int or count < 0:
                raise ValueError(f'invalid field coverage: {kind}')
            if evidence.get('Empty') is not True or evidence.get('Comparable') is not True:
                raise ValueError(f'incomplete comparison probes: {kind}')
        if row != {**small, 'Linked': row['Linked']} or (small['Linked'] and not row['Linked']):
            raise ValueError(f'inconsistent profile evidence: {kind}')
        if (row['Import'] or row['Move']) and not row['Match']:
            raise ValueError(f'proposal without state matching: {kind}')
        rows[kind] = (True, row['Linked'], small['Linked'], row['Empty'], row['Comparable'], row['DriftFields'], row['Match'],
                      row['Import'], row['Move'], kind in implemented and kind in documented, kind in plans)
    return rows


def main():
    isolation.exit_on_signals()
    pin = json.loads(PINS.read_text())['aws']
    tool = './tools/inventory-capabilities'
    full = go_json(tool)
    core = go_json(tool, tags='tfm_select,tfm_aws,tfm_local,tfm_aws_core,disable_grpc_modules,grpcnotrace,validator_novalidatefn')
    gap = go_json('./tools/aws-gap-inventory', '-format', 'json')
    rows = matrix(full, core, gap, plan_types(pin))
    unsupported = json.loads((ROOT / 'providers/aws/unsupported_resources.json').read_text())['resources']
    check_proposals(rows, proposal_types(), json.loads((ROOT / 'internal/adoption/withheld.json').read_text())['types'],
                    {entry['resource'] for entry in unsupported if entry['status'] == 'not-importable'})
    print('''# AWS inventory capabilities

Generated with `python3 tests/providers/inventory_capabilities.py`. Do not edit by hand.

Each row is an AWS type registered for **offline** snapshots. This is not a list of all
Terraformer importers or all AWS provider resources. Counts are independent.

- **Full / Core**: discovery reader linked in the default build / `infra -aws-core`.
  A reader does not guarantee permissions, completeness or ownership. Builds without
  AWS have no AWS readers.
- **Empty**: the offline comparator accepts identical, complete empty collections
  in the correct scope. This exercises no resource pairs.
- **Compare**: the comparator pairs identical synthetic account-owned observations
  without findings and detects presence drift when one is removed. For Lambda
  aliases and function URLs it reports an unknown presence instead.
- **Drift fields**: number of catalog fields individually changed on a paired
  observation and reported as drift by name. Each field must also compare equal
  for identical nonempty values. A missing field on one side or an explicit empty
  value on either side must produce an unknown finding. Omission on both sides
  must count as unobserved, with partial projection and no finding. Zero means
  the type declares no comparison fields. The total counts fields across types,
  not types or probe cases.
  Synthetic IDs and values exercise offline comparison, not live reader coverage,
  provider state validity, importability or full configuration parity.
- **Match**: the catalog defines a state identity pattern. Individual IDs and scope
  still have to match. A display name is not evidence of identity.
- **Import / Move proposal**: adoption allows this type of suggestion in principle.
  [Ownership, coverage and destination checks](adoption.md) can still withhold it.
  For each yes, a functional fixture scans a simulated API, asks for the block and plans
  it with Terraform and OpenTofu without changes, except for two settings of a secret
  that exist only in the state. For each no, the
  [adoption guide](adoption.md#why-other-types-are-withheld) gives the reasons.
- **Importer**: both the [AWS source scan](aws-gap-inventory.md) and [service guide](aws.md)
  list this type for Terraformer import. This is static evidence, not an upstream
  `ImportState` check or proof of a successful refresh. No means not confirmed by both.
- **Plan fixture**: a `P` claim in `tests/providers/pins.json` backed by a functional
  fixture expecting this type at the named version. This covers the import harness,
  not live AWS, every resource variant, or inventory/adoption behavior. Generating
  this report does not rerun the plans.

## Refresh

From the repository root, run `python3 tests/providers/inventory_capabilities.py`
with Go, Docker and Python 3.11+ and capture stdout in a temporary file. Replace
`docs/inventory-capabilities.md` only after success and review the diff. The AWS
inventory capabilities check uploads the generated file even on drift. After merging
parallel changes, use the artifact from the combined revision, not either branch's table.
''')
    print(f"## {pin['source']} {pin['version']} — {len(rows)} registered types\n")
    print('| Type | ' + ' | '.join(COLUMNS) + ' |')
    print('| --- |' + ' ---: |' * len(COLUMNS))
    print('| **Total** | ' + ' | '.join(str(sum(column)) for column in zip(*rows.values())) + ' |')
    for kind, values in rows.items():
        cells = (str(value) if column == 'Drift fields' else 'yes' if value else 'no'
                 for column, value in zip(COLUMNS, values))
        print(f'| `{kind}` | ' + ' | '.join(cells) + ' |')


if __name__ == '__main__':
    main()
