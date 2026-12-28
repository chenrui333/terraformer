# SPDX-License-Identifier: Apache-2.0
"""Run one command per case, several at a time.

parallel.py JOBS CASE... -- COMMAND...

Prints the output of each case in one piece when it ends, so that shards.py can
read it. Fails when a case failed, but always runs the others.
"""
from concurrent.futures import ThreadPoolExecutor, as_completed
import subprocess
import sys

import shards


def run(jobs, cases, command):
    failed = []
    with ThreadPoolExecutor(jobs) as pool:
        running = {pool.submit(subprocess.run, [*command, case], stdout=subprocess.PIPE, stderr=subprocess.STDOUT): case
                   for case in cases}
        for done in as_completed(running):
            result = done.result()
            sys.stdout.write(result.stdout.decode(errors='replace'))
            sys.stdout.flush()
            if result.returncode:
                failed.append(running[done])
    return sorted(failed)


def longest_first(cases):
    """A long case that starts last leaves the other places empty."""
    known = shards.known_seconds()
    return sorted(cases, key=lambda case: -shards.seconds(case, known))


if __name__ == '__main__':
    split = sys.argv.index('--')
    if failures := run(int(sys.argv[1]), longest_first(sys.argv[2:split]), sys.argv[split + 1:]):
        raise SystemExit('Failed cases: ' + ', '.join(failures))
