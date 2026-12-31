# SPDX-License-Identifier: Apache-2.0
"""Cold processes, warm filesystem; never contact a cloud or install plugins.

measure BINARY VERSION DIGESTS [SIZE...]: time replays and record output digests
diff BASELINE HEAD: compare two digest files; ACCEPT_OUTPUT_CHANGE=true allows a change
run LOG COMMAND...: used by measure; print the time and peak memory of one process
"""

import hashlib
import json
import os
from pathlib import Path
import shutil
import statistics
import subprocess
import sys
import tempfile
import time


def write_plan(path, version, count, changed):
    with path.open('w') as stream:
        header = dict(Version=version, Provider='cloudflare', Options=dict(
            Resources=['dns'], PathPattern='{output}/{provider}/{service}/',
            PathOutput='output', State='local', Output='hcl', Connect=False, Compact=False))
        stream.write(json.dumps(header)[:-1] + ',"ImportedResource":{"dns":[')
        for i in range(count):
            if i:
                stream.write(',')
            name = f'tfer--item{i}'
            kind = 'cloudflare_dns_record'
            item = dict(name=f'item{i}.example.org', type='A',
                        content='192.0.2.2' if changed and i < count // 100 else '192.0.2.1')
            attrs = dict(id=str(i), **item)
            stream.write(json.dumps(dict(InstanceInfo=dict(Type=kind, Id=f'{kind}.{name}'),
                                         InstanceState=dict(ID=str(i), Attributes=attrs, typed_attributes=attrs),
                                         ResourceName=name, Provider='cloudflare', Item=item)))
        stream.write(']}}')


def sample(binary, root, *args):
    """Run once. Return milliseconds and the peak RSS in MiB."""
    env = dict(HOME=str(root), TF_DATA_DIR=str(root / 'tfdata'), CHECKPOINT_DISABLE='1', PATH='/usr/bin:/bin')
    # On Linux, the peak of a new process starts at the peak of its parent. This
    # one reads whole states, up to 240 MiB. So a small process starts the binary.
    done = subprocess.run([sys.executable, '-S', Path(__file__).resolve(), 'run', root / 'stderr', binary, *args],
                          cwd=root, env=env, stdout=subprocess.PIPE, text=True)
    if done.returncode:
        raise SystemExit((root / 'stderr').read_text()[-2000:])
    elapsed, peak = map(float, done.stdout.split())
    return elapsed, peak


def run(log, *command):
    start = time.monotonic_ns()
    with open(log, 'wb') as errors:
        with subprocess.Popen(command, stdout=subprocess.DEVNULL, stderr=errors) as proc:
            _, status, usage = os.wait4(proc.pid, 0)
            proc.returncode = os.waitstatus_to_exitcode(status)
    print((time.monotonic_ns() - start) / 1e6, usage.ru_maxrss / (1024 if sys.platform == 'linux' else 1048576))
    sys.exit(proc.returncode != 0)


def fingerprint(root, version, count):
    module = root / 'output/cloudflare/dns'
    with (module / 'terraform.tfstate').open() as state:
        if len(json.load(state)['resources']) != count:
            raise ValueError('unexpected state inventory')
    # Include the manifest and any file only one revision writes. The version is
    # the only expected difference between two builds; leave everything else.
    return {str(path.relative_to(module)): hashlib.sha256(
                path.read_bytes().replace(version.encode(), b'VERSION')).hexdigest()
            for path in sorted(module.rglob('*')) if path.is_file()}


def replay(binary, version, root, count):
    base, changed = root / 'base.json', root / 'changed.json'
    write_plan(base, version, count, False)
    write_plan(changed, version, count, True)
    results = {'fresh': [], 'unchanged': [], 'changed': []}
    reference = {}
    for _ in range(5):
        for mode, plan in [('fresh', base), ('unchanged', base), ('changed', changed)]:
            results[mode].append(sample(binary, root, 'import', 'plan', plan))
            current = fingerprint(root, version, count)
            if current != reference.setdefault(mode, current):
                raise ValueError(f'non-deterministic {mode} output')
        if reference['fresh'] != reference['unchanged']:
            raise ValueError('unchanged replay changed output')
        for name in ('dns_record.tf', 'terraform.tfstate'):
            if reference['changed'][name] == reference['fresh'][name]:
                raise ValueError(f'stale changed output: {name}')
        shutil.rmtree(root / 'output')
    for mode, pairs in results.items():
        ms, rss = map(statistics.median, zip(*pairs))
        print(f'{version} {count} {mode}: {ms:.2f} ms, {rss:.2f} MiB; samples={pairs}')
    return {f'{count} {mode}': digests for mode, digests in reference.items()}


def measure(binary, version, output, *sizes):
    digests = {}
    with tempfile.TemporaryDirectory() as work:
        root = Path(work)
        for args in [('version',), ('import', '--help')]:
            sample(binary, root, *args)  # Prime the filesystem cache for both revisions.
            samples = [sample(binary, root, *args) for _ in range(9)]
            ms, rss = map(statistics.median, zip(*samples))
            print(f'{version} startup {" ".join(args)}: {ms:.2f} ms, {rss:.2f} MiB')
        for size in map(int, sizes or (1000, 10000, 100000)):
            digests |= replay(binary, version, root, size)
    Path(output).write_text(json.dumps(digests, indent=2) + '\n')


def combined(digests):
    return hashlib.sha256(json.dumps(digests, sort_keys=True).encode()).hexdigest()


def diff(baseline, head):
    old, new = (json.loads(Path(path).read_text()) for path in (baseline, head))
    if not old or old.keys() != new.keys():
        raise SystemExit(f'incomplete comparison: {sorted(old)} and {sorted(new)}')
    rows = ['', '| Output | Baseline SHA-256 | Head SHA-256 | Changed files |', '|---|---|---|---|']
    differs = False
    for case in old:
        files = [name for name in sorted(old[case].keys() | new[case].keys())
                 if old[case].get(name) != new[case].get(name)]
        differs |= bool(files)
        rows.append(f'| {case} | {combined(old[case])} | {combined(new[case])} | {", ".join(files) or "none"} |')
    print('\n'.join(rows))
    with open(os.environ['GITHUB_STEP_SUMMARY'], 'a') as summary:
        print('\n'.join(rows), file=summary)
    if differs:
        if os.environ.get('ACCEPT_OUTPUT_CHANGE') != 'true':
            raise SystemExit('::error::Replay output differs between revisions. '
                             'Set accept_output_change only if this is intended.')
        print('::warning::Accepted a replay output difference between revisions.')


if __name__ == '__main__':
    {'measure': measure, 'diff': diff, 'run': run}[sys.argv[1]](*sys.argv[2:])
