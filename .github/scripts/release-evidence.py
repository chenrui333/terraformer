#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""List the runs that qualify one commit of main for a release, and what is missing.

release-evidence.py COMMIT_SHA | TAG
release-evidence.py --recover TAG   do not ask for evidence of v0.22.0 and older commits

Each row needs one successful run of that exact commit on main. A result of
another commit never counts, also not one with the same files.
"""
import json
import os
import re
import subprocess
import sys

REPO = os.environ.get('GH_REPO', 'chenrui333/terraformer')
TARGETS = [f'{system}-{arch}' for system in ('linux', 'darwin', 'windows') for arch in ('amd64', 'arm64')]
# v0.22.0. This commit and those before it have no complete evidence. Their
# recovery still repeats every gate of the release workflow.
LAST_WITHOUT = '446cdbd8bf8c91456de49795ce813c08ffff9bfb'
# What, workflow, jobs that must succeed in one successful run, how to start it,
# and a step that must not be skipped in these jobs.
CHECKS = (
    ('Full suite on Linux and macOS', 'test.yml',
     ['full test (ubuntu-latest)', 'full test (macos-latest)', 'provider dependency preflight (full)'], '', None),
    ('Lint', 'linter.yml', ['golangci-lint'], '', None),
    ('Source vulnerability scan', 'govulncheck.yml', ['source scan (blocking)'], '', None),
    ('Generated AWS inventory', 'inventory-capabilities.yml', ['matrix'], '', None),
    ('Every functional provider case', 'qualify-providers.yml', ['functional result (all)'],
     ' -f functional=true', None),
    # Only a run of every provider has these jobs.
    ('Provider schemas, generated state, races and publication', 'qualify-providers.yml',
     [f'publication ({system}-latest)' for system in ('ubuntu', 'macos', 'windows')] + ['state result'], '', None),
    ('Release build, executed on every platform', 'release.yaml',
     [f'Execute snapshot ({target})' for target in TARGETS], ' -f native_smoke=true',
     'Exercise the review-only binary'),
)


def api(path):
    pages = json.loads(subprocess.check_output(
        ['gh', 'api', '--paginate', '--slurp', f'repos/{REPO}/{path}'], text=True))
    return [row for page in pages for row in page['jobs' if '/jobs' in path else 'workflow_runs']]


def exempt(sha):
    result = subprocess.run(['git', 'merge-base', '--is-ancestor', sha, LAST_WITHOUT])
    if result.returncode > 1:
        result.check_returncode()
    return result.returncode == 0


def passed(job, step):
    return job['conclusion'] == 'success' and (
        step is None or any(s['name'] == step and s['conclusion'] == 'success' for s in job['steps']))


def evidence(api, sha):
    runs = [run for run in api(f'actions/runs?head_sha={sha}&branch=main&per_page=100')
            if run['head_sha'] == sha and run['head_branch'] == 'main' and run['conclusion'] == 'success'
            and run['event'] in ('push', 'schedule', 'workflow_dispatch')]
    results = {}
    for what, workflow, jobs, options, step in CHECKS:
        found = None
        for run in runs:
            if run['path'] != f'.github/workflows/{workflow}':
                continue
            if run['id'] not in results:
                results[run['id']] = api(f"actions/runs/{run['id']}/jobs?filter=latest&per_page=100")
            if {job['name'] for job in results[run['id']] if passed(job, step)}.issuperset(jobs):
                found = run['html_url']
                break
        yield what, found, f'gh workflow run {workflow} -R {REPO} --ref main{options}'


def main():
    *recover, name = sys.argv[1:] or ['']
    if recover not in ([], ['--recover']) or not re.fullmatch(r'[0-9a-f]{40}|v\d+\.\d+\.\d+', name):
        raise SystemExit(__doc__)
    sha = subprocess.check_output(['git', 'rev-parse', '--verify', name + '^{commit}'], text=True).strip()
    if recover and exempt(sha):
        print(f'{name} is not newer than v0.22.0, which is older than this check.')
        return
    missing = 0
    for what, run, command in evidence(api, sha):
        print(f'{what}: {run or "MISSING"}')
        if not run:
            missing += 1
            print(f'  Finish or re-run an existing run first. To start a new one while main is at this commit:\n  {command}')
    if missing:
        raise SystemExit(f'{missing} of {len(CHECKS)} checks are missing for {sha}. Do not release it.')
    print(f'{sha} is qualified.')


if __name__ == '__main__':
    main()
