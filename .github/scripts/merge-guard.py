#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Check a pull request before a merge. It never merges anything itself.

merge-guard.py check PR REVIEWED_SHA   may this exact head be merged now?
merge-guard.py start BRANCH [PR...]    test the heads of open pull requests together
"""
import json
import os
import re
import subprocess
import sys

REPO = os.environ.get('GH_REPO', 'chenrui333/terraformer')
WORKFLOWS = '.github/workflows/'
# Every pull request starts these. Others depend on the changed paths.
ALWAYS = ('test.yml', 'linter.yml', 'govulncheck.yml')
HEADS = re.compile(r'\b(\d+):([0-9a-f]{12})\b')


def api(path):
    return json.loads(subprocess.check_output(['gh', 'api', f'repos/{REPO}/{path}'], text=True))


def merged_as_tested(api, commit, heads):
    """Is this commit the squash merge of a head that the run contained?"""
    number = re.search(r'\(#(\d+)\)$', commit['commit']['message'].split('\n')[0])
    if not number or number[1] not in heads:
        return False
    pull = api(f'pulls/{number[1]}')
    return pull['merge_commit_sha'] == commit['sha'] and pull['head']['sha'].startswith(heads[number[1]])


def integration_run(api, base, tip, number, sha):
    """Find a passed run with this head whose other changes are all that the base got since."""
    runs = api(f'actions/workflows/test.yml/runs?event=workflow_dispatch&branch={base}&status=success&per_page=50')
    for run in runs['workflow_runs']:
        heads = dict(HEADS.findall(run['display_title']))
        if heads.get(str(number)) != sha[:12]:
            continue
        since = api(f"compare/{run['head_sha']}...{tip}")
        if (since['status'] in ('ahead', 'identical') and since['total_commits'] == len(since['commits'])
                and all(merged_as_tested(api, commit, heads) for commit in since['commits'])):
            return run['html_url']
    return None


def problems(api, number, reviewed):
    pull = api(f'pulls/{number}')
    sha, base = pull['head']['sha'], pull['base']['ref']
    if pull['state'] != 'open' or pull['draft']:
        yield 'the pull request is not open for a merge'
    if sha != reviewed:
        yield f'the review covers {reviewed}, but the head is {sha}'
        return
    latest = {}
    for run in api(f'actions/runs?head_sha={sha}&event=pull_request&per_page=100')['workflow_runs']:
        name = run['path'].removeprefix(WORKFLOWS)
        if name not in latest or run['created_at'] > latest[name]['created_at']:
            latest[name] = run
    for name in ALWAYS:
        if name not in latest:
            yield f'{name} did not run for this head'
    for name, run in sorted(latest.items()):
        if run['conclusion'] not in ('success', 'skipped'):
            yield f"{name} is {run['conclusion'] or run['status']}: {run['html_url']}"
    # GitHub tests a merge with the base of that moment, also in a re-run.
    moved = api(f'activity?ref=refs/heads/{base}&per_page=1')[0]
    if any(run['created_at'] <= moved['timestamp'] for run in latest.values()):
        if run := integration_run(api, base, moved['after'], number, sha):
            print(f'{base} moved after the checks. Tested together in {run}')
        else:
            yield (f"{base} moved to {moved['after'][:9]} after the checks, and no integration run covers this head: "
                   f'merge-guard.py start {base}')


def heads_for(api, base, numbers):
    pulls = {str(pull['number']): pull for pull in api(f'pulls?state=open&base={base}&per_page=100')}
    if unknown := sorted(set(numbers) - set(pulls)):
        raise SystemExit(f'not an open pull request into {base}: {", ".join(unknown)}')
    chosen = numbers or [number for number, pull in pulls.items() if not pull['draft']]
    if not chosen:
        raise SystemExit(f'no open pull request into {base}')
    return ' '.join(f"{number}:{pulls[number]['head']['sha'][:12]}" for number in sorted(chosen, key=int))


def main():
    match sys.argv[1:]:
        case ['check', number, reviewed] if number.isdigit() and re.fullmatch('[0-9a-f]{40}', reviewed):
            if found := list(problems(api, number, reviewed)):
                raise SystemExit('Do not merge:\n- ' + '\n- '.join(found))
            print(f'gh pr merge {number} -R {REPO} --squash --match-head-commit {reviewed}')
        case ['start', base, *numbers]:
            heads = heads_for(api, base, numbers)
            subprocess.check_call(['gh', 'workflow', 'run', 'test.yml', '-R', REPO, '--ref', base, '-f', f'heads={heads}'])
            print(f'Testing {heads} together on {base}')
        case _:
            raise SystemExit(__doc__)


if __name__ == '__main__':
    main()
