#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Merge a pull request only when its exact result was tested.

merge-guard.py check PR REVIEWED_SHA   may this exact head be merged now?
merge-guard.py merge PR REVIEWED_SHA   check it, then merge it
merge-guard.py start BRANCH PR...      test one merge of these heads on the branch
merge-guard.py apply TREE PR:SHA...    build that merge in a checkout (used by the workflow)

The evidence is a Git tree: a passed run counts only if it tested the same files
that the merge now gives. "merge" reads the base again right before it merges,
and GitHub refuses another head. A push to the base in the second between them
is not detected, so let one person or agent merge at a time.
"""
import json
import os
import re
import subprocess
import sys

REPO = os.environ.get('GH_REPO', 'chenrui333/terraformer')
WORKFLOWS = '.github/workflows/'
# Every pull request starts these. Others depend on the changed paths.
ALWAYS = {'test.yml', 'linter.yml', 'govulncheck.yml'}
# The run-name of the workflows. GitHub's own link from a run to its pull
# request shows the base of today, not the one that the run tested.
TESTED = re.compile(r'#(\d+) into (\S+) as ([0-9a-f]{40}):')
INTEGRATION = re.compile(r'integration ([0-9a-f]{40}):')


def api(path):
    return json.loads(subprocess.check_output(['gh', 'api', f'repos/{REPO}/{path}'], text=True))


def git(*args):
    identity = {f'GIT_{role}_{key}': 'integration' for role in ('AUTHOR', 'COMMITTER') for key in ('NAME', 'EMAIL')}
    return subprocess.run(['git', *args], text=True, stdout=subprocess.PIPE, check=True, env=os.environ | identity).stdout.strip()


def fetch(*refs):
    git('fetch', '--quiet', 'origin', *refs)


def combine(base, heads):
    """Merge the heads into base without a checkout. Returns the commit and its tree."""
    commit = base
    for head in heads:
        try:
            tree = git('merge-tree', '--write-tree', '--name-only', commit, head).split('\n')[0]
        except subprocess.CalledProcessError as error:
            raise SystemExit(f'{head} does not merge with what is before it:\n{error.stdout}') from error
        commit = git('commit-tree', tree, '-p', commit, '-p', head, '-m', f'Merge {head}')
    return commit, git('rev-parse', commit + '^{tree}')


def result_tree(base, number, sha):
    fetch(f'refs/heads/{base}', f'refs/pull/{number}/head')
    return combine(tip(api, base), [sha])[1]


def tip(api, base):
    return api(f'git/ref/heads/{base}')['object']['sha']


def newest_checks(api, number, base, sha):
    """The runs of the last event of this pull request, and the merge commit that they tested."""
    events = {}
    for run in api(f'actions/runs?head_sha={sha}&event=pull_request&per_page=100')['workflow_runs']:
        found = TESTED.match(run['display_title'])
        if found and found[1] == str(number) and found[2] == base:
            events.setdefault(found[3], []).append(run)
    return max(events.items(), key=lambda event: max(run['created_at'] for run in event[1]), default=(None, []))


def problems(api, number, reviewed, result_tree=result_tree):
    pull = api(f'pulls/{number}')
    sha, base = pull['head']['sha'], pull['base']['ref']
    if pull['state'] != 'open' or pull['draft']:
        yield 'the pull request is not open for a merge'
    if sha != reviewed:
        yield f'the review covers {reviewed}, but the head is {sha}'
        return
    tested, runs = newest_checks(api, number, base, sha)
    names = {run['path'].removeprefix(WORKFLOWS): run for run in sorted(runs, key=lambda run: run['created_at'])}
    for name in sorted(ALWAYS - names.keys()):
        yield f'{name} did not run for this head and {base}'
    for name, run in sorted(names.items()):
        if run['conclusion'] != 'success':
            yield f"{name} is {run['conclusion'] or run['status']}: {run['html_url']}"
    if not tested:
        return
    tree = result_tree(base, number, sha)
    if api(f'git/commits/{tested}')['tree']['sha'] == tree:
        return
    for run in api(f'actions/workflows/test.yml/runs?event=workflow_dispatch&branch={base}&status=success&per_page=50')['workflow_runs']:
        found = INTEGRATION.match(run['display_title'])
        if found and found[1] == tree:
            return
    yield (f'{base} changed after the checks, and no run tested the files that this merge gives now: '
           f'merge-guard.py start {base} {number}')


def merge(api, number, reviewed, call=subprocess.check_call, result_tree=result_tree):
    base = api(f'pulls/{number}')['base']['ref']
    before = tip(api, base)
    if found := list(problems(api, number, reviewed, result_tree)):
        raise SystemExit('Do not merge:\n- ' + '\n- '.join(found))
    if tip(api, base) != before:
        raise SystemExit(f'{base} moved during the check. Check again.')
    call(['gh', 'pr', 'merge', str(number), '-R', REPO, '--squash', '--match-head-commit', reviewed])


def apply(tree, heads):
    """Check out the merge of exactly these heads, and only if it has this tree."""
    shas = []
    for item in heads:
        number, sha = re.fullmatch(r'(\d+):([0-9a-f]{40})', item).groups()
        fetch(f'refs/pull/{number}/head')
        if git('rev-parse', 'FETCH_HEAD') != sha:
            raise SystemExit(f'#{number} is no longer at {sha}. Start again.')
        shas.append(sha)
    commit, built = combine('HEAD', shas)
    if built != tree:
        raise SystemExit(f'The branch moved: this merge gives {built}, not {tree}. Start again.')
    git('checkout', '--quiet', '--detach', commit)


def start(base, numbers):
    pulls = [api(f'pulls/{number}') for number in numbers]
    if wrong := [str(pull['number']) for pull in pulls if pull['state'] != 'open' or pull['base']['ref'] != base]:
        raise SystemExit(f'not an open pull request into {base}: {", ".join(wrong)}')
    fetch(f'refs/heads/{base}', *(f'refs/pull/{number}/head' for number in numbers))
    tree = combine(tip(api, base), [pull['head']['sha'] for pull in pulls])[1]
    heads = ' '.join(f"{pull['number']}:{pull['head']['sha']}" for pull in pulls)
    subprocess.check_call(['gh', 'workflow', 'run', 'test.yml', '-R', REPO, '--ref', base, '-f', f'tree={tree}', '-f', f'heads={heads}'])
    print(f'Testing {heads} on {base} as tree {tree}')


def main():
    match sys.argv[1:]:
        case ['check' | 'merge' as command, number, reviewed] if number.isdigit() and re.fullmatch('[0-9a-f]{40}', reviewed):
            if command == 'merge':
                merge(api, number, reviewed)
            elif found := list(problems(api, number, reviewed)):
                raise SystemExit('Do not merge:\n- ' + '\n- '.join(found))
            else:
                print(f'Ready: merge-guard.py merge {number} {reviewed}')
        case ['start', base, *numbers] if numbers and all(number.isdigit() for number in numbers):
            start(base, numbers)
        case ['apply', tree, *heads] if heads:
            apply(tree, heads)
        case _:
            raise SystemExit(__doc__)


if __name__ == '__main__':
    main()
