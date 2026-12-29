# SPDX-License-Identifier: Apache-2.0
"""Run one command per case, several at a time.

parallel.py JOBS CASE... -- COMMAND...

Prints the output of each case in one piece when it ends, so that shards.py can
read it. Fails when a case failed, but always runs the others.
"""
from concurrent.futures import ThreadPoolExecutor, as_completed
import signal
import subprocess
import sys

import shards


def run(jobs, cases, command):
    failed, children, stopped = [], set(), []

    def start(case):
        if stopped:
            return subprocess.CompletedProcess(case, 1, b'')
        with subprocess.Popen([*command, case], stdout=subprocess.PIPE, stderr=subprocess.STDOUT) as child:
            children.add(child)
            if stopped:  # since the first look
                child.terminate()
            output = child.stdout.read()
            children.remove(child)
        return subprocess.CompletedProcess(case, child.returncode, output)

    def stop(number, frame):
        """End the running cases, and wait until each has removed its container."""
        stopped.append(number)
        for child in list(children):
            child.terminate()

    previous = {number: signal.signal(number, stop) for number in (signal.SIGHUP, signal.SIGINT, signal.SIGTERM)}
    with ThreadPoolExecutor(jobs) as pool:
        running = {pool.submit(start, case): case for case in cases}
        for done in as_completed(running):
            result = done.result()
            sys.stdout.write(result.stdout.decode(errors='replace'))
            sys.stdout.flush()
            if result.returncode:
                failed.append(running[done])
    for number, handler in previous.items():
        signal.signal(number, handler)
    return sorted(failed)


def longest_first(cases):
    """A long case that starts last leaves the other places empty."""
    known = shards.known_seconds()
    return sorted(cases, key=lambda case: -shards.seconds(case, known))


if __name__ == '__main__':
    split = sys.argv.index('--')
    if failures := run(int(sys.argv[1]), longest_first(sys.argv[2:split]), sys.argv[split + 1:]):
        raise SystemExit('Failed cases: ' + ', '.join(failures))
