# SPDX-License-Identifier: Apache-2.0
"""Cold processes, warm filesystem; never contact a cloud or install plugins."""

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


def write_plan(path, count, changed):
    with path.open('w') as stream:
        header = dict(Version=sys.argv[2], Provider='cloudflare', Options=dict(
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


def sample(root, *args):
    env = dict(HOME=str(root), TF_DATA_DIR=str(root / 'tfdata'), CHECKPOINT_DISABLE='1', PATH='/usr/bin:/bin')
    start = time.monotonic_ns()
    with (root / 'stderr').open('wb') as log:
        with subprocess.Popen([sys.argv[1], *args], cwd=root, env=env,
                              stdout=subprocess.DEVNULL, stderr=log) as proc:
            _, status, usage = os.wait4(proc.pid, 0)
            proc.returncode = os.waitstatus_to_exitcode(status)
    elapsed = (time.monotonic_ns() - start) / 1e6
    if proc.returncode:
        raise SystemExit((root / 'stderr').read_text()[-2000:])
    return elapsed, usage.ru_maxrss / (1024 if sys.platform == 'linux' else 1048576)


def fingerprint(root, count):
    module = root / 'output/cloudflare/dns'
    with (module / 'terraform.tfstate').open() as state:
        if len(json.load(state)['resources']) != count:
            raise ValueError('unexpected state inventory')
    digests = {}
    for name in ('dns_record.tf', 'outputs.tf', 'provider.tf', 'terraform.tfstate'):
        with (module / name).open('rb') as source:
            digests[name] = hashlib.file_digest(source, 'sha256').hexdigest()
    return digests


def compare(root, count):
    base, changed = root / 'base.json', root / 'changed.json'
    write_plan(base, count, False)
    write_plan(changed, count, True)
    results = {'fresh': [], 'unchanged': [], 'changed': []}
    reference = {}
    for _ in range(5):
        for mode, plan in [('fresh', base), ('unchanged', base), ('changed', changed)]:
            results[mode].append(sample(root, 'import', 'plan', plan))
            current = fingerprint(root, count)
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
        print(f'{sys.argv[2]} {count} {mode}: {ms:.2f} ms, {rss:.2f} MiB; samples={pairs}')


if __name__ == '__main__':
    with tempfile.TemporaryDirectory() as work:
        root = Path(work)
        for args in [('version',), ('import', '--help')]:
            sample(root, *args)  # Prime the filesystem cache for both revisions.
            samples = [sample(root, *args) for _ in range(9)]
            ms, rss = map(statistics.median, zip(*samples))
            print(f'{sys.argv[2]} startup {" ".join(args)}: {ms:.2f} ms, {rss:.2f} MiB')
        for size in (1000, 10000, 100000):
            compare(root, size)
