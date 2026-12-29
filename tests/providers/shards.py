# SPDX-License-Identifier: Apache-2.0
"""Split long functional runs across runners and check the combined result.

plan SELECTOR...            print the job matrix as JSON
check RESULT DIR SELECTOR...  require one pass for every selected case
times LOG...                print median seconds of these runs for case_seconds.json
"""
from collections import Counter, defaultdict
import json
import math
from pathlib import Path
import re
import statistics
import sys

import functional

# functional.sh runs three cases at a time, so two runners are enough. Each
# runner also needs about six minutes to restore, build and download.
SHARDS = 2
# The sum of the case times, not the time on the clock. A single publisher
# stays below this.
ONE_RUNNER_SECONDS = 70 * 60
TIMES = Path(__file__).with_name('case_seconds.json')
KUBERNETES = re.compile(r'^--- (PASS|FAIL): TestKubernetesAndHelmImport \(([\d.]+)s\)', re.M)
CASE = re.compile(r'^(PASS|FAIL) ([a-z][\w-]*) ', re.M)
SECONDS = re.compile(r'^SECONDS ([a-z][\w-]*) ([\d.]+)$', re.M)


def known_seconds():
    return json.loads(TIMES.read_text())


def seconds(case, known):
    return known.get(case, statistics.median(known.values()))


def plan(selectors):
    cases, known = functional.select(selectors), known_seconds()
    count = SHARDS if sum(seconds(case, known) for case in cases) > ONE_RUNNER_SECONDS else 1
    shards, loads = [[] for _ in range(count)], [0] * count
    # Give the longest remaining case to the least loaded runner.
    for case in sorted(cases, key=lambda case: (-seconds(case, known), case)):
        index = loads.index(min(loads))
        shards[index].append(case)
        loads[index] += seconds(case, known)
    return [{'name': 'qualify' if count == 1 else f'qualify ({index}/{count})', 'shard': index,
             # Exact names: a bare "github" would also select every github_* case.
             'cases': ','.join('=' + case for case in sorted(shard))}
            for index, shard in enumerate(shards, 1)]


def results(text):
    yield from ((status, 'kubernetes') for status, _ in KUBERNETES.findall(text))
    yield from CASE.findall(text)


def problems(selectors, result, logs):
    if result != 'success':
        yield f'the functional jobs did not all succeed: {result or "no result"}'
    found = [row for log in sorted(logs.rglob('*.log')) for row in results(log.read_text(errors='replace'))]
    passed = Counter(case for status, case in found if status == 'PASS')
    failed = {case for status, case in found if status == 'FAIL'}
    selected = set(functional.select(selectors))
    for case in sorted(selected | passed.keys() | failed):
        if case not in selected:
            yield f'{case}: not selected'
        elif case in failed:
            yield f'{case}: failed'
        elif not passed[case]:
            yield f'{case}: did not finish'
        elif passed[case] > 1:
            yield f'{case}: passed {passed[case]} times'


def times(texts):
    # Hosted runners differ by up to 40%, so one run is not a good weight.
    measured = defaultdict(list)
    for text in texts:
        for case, value in [('kubernetes', value) for _, value in KUBERNETES.findall(text)] + SECONDS.findall(text):
            measured[case].append(float(value))
    return {case: math.ceil(statistics.median(values)) for case, values in measured.items()}


def main():
    command, *args = sys.argv[1:]
    if command == 'plan':
        print(json.dumps(plan(args)))
    elif command == 'check':
        result, logs, *selectors = args
        if errors := list(problems(selectors, result, Path(logs))):
            raise SystemExit('\n'.join(errors))
        print(f'All {len(functional.select(selectors))} selected executable cases passed once.')
    elif command == 'times':
        print(json.dumps(times(Path(log).read_text() for log in args), indent=2, sort_keys=True))
    else:
        raise SystemExit(__doc__)


if __name__ == '__main__':
    main()
