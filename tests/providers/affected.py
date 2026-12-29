# SPDX-License-Identifier: Apache-2.0
"""Select existing offline cases affected by a main-branch change."""
import json
from pathlib import Path
import re
import subprocess
import sys


SHARED = {f'tests/providers/{name}' for name in ('functional.py', 'functional.sh', 'parallel.py', 'qualify.py')} | {
    'tests/isolation/run.py', 'tests/isolation/fetch.py', 'tests/isolation/isolation.go', 'tests/isolation/variables.txt',
    'internal/credentials/sensitive.json', 'terraformutils/argument_defaults.json'}


def affected(files, modules, imports, available):
    result = set()
    for filename in files:
        # Every case uses the harness and the shared import and output paths.
        if (filename in SHARED or re.fullmatch(r'((?:internal|terraformutils)/.*|cmd/(?!provider_cmd_)[^/]+|main)\.go', filename)
                and not filename.endswith('_test.go')):
            return ['all']
        if filename.startswith('tests/kubernetes/'):
            result.add('kubernetes')  # paired with Helm
        if filename.startswith('tests/providers/yandex/'):
            result.add('yandex')
        if filename.endswith('_test.go'):
            continue
        # Helpers such as aws_api.py carry their provider's prefix too.
        if re.fullmatch(r'tests/providers/(?!test_)[^/]+\.py', filename):
            result.add(Path(filename).stem.split('_')[0])
        if filename == 'tests/providers/azuread_case.py':
            result.add('azurerm')  # shares the Entra login fixture
        match = re.fullmatch(r'providers/([^/]+)/.*\.go|cmd/provider_cmd_([a-z0-9]+)\.go', filename)
        if match:
            result.add(match[1] or match[2])
    if modules:
        for package, paths in imports:
            if any(path == mod or path.startswith(mod + '/') for mod in modules for path in paths):
                result.add(package)
    if result.intersection({'gcp', 'google'}):
        result.update({'google', 'google-beta'})
    if 'azure' in result:
        result.add('azurerm')
    return sorted(result.intersection(available))


def provider_imports():
    for file in Path('providers').rglob('*.go'):
        if not file.name.endswith('_test.go'):
            yield file.parts[1], re.findall(r'^\s*(?:import\s+)?(?:[\w.]+\s+)?"([^"\n]+)"', file.read_text(), re.M)


def select(base, head='HEAD'):
    def git(*args):
        return subprocess.check_output(['git', *args], text=True)

    # Preserve both paths: moving production code into a test file still
    # removes a production input, even if the contents are identical.
    files = set(git('diff', '--no-renames', '--name-only', base, head).splitlines())
    cases = {file.stem.split('_')[0] for file in Path(__file__).parent.glob('*_case.py')}
    cases.update({'kubernetes', 'helm', 'google-beta'})
    modules = set()
    if 'go.mod' in files:
        diff = git('diff', '-U0', base, head, '--', 'go.mod')
        modules.update(re.findall(r'^[+-]\s*(?:require\s+)?(\S+)\s+v\d', diff, re.M))
    if 'tests/providers/pins.json' in files:
        pins = 'tests/providers/pins.json'
        before = json.loads(git('show', base + ':' + pins)) if git('ls-tree', base, '--', pins) else {}
        after = json.loads(git('show', head + ':' + pins))
        files.update(f'tests/providers/{name}_case.py' for name in after if before.get(name) != after[name])
    return affected(files, modules, provider_imports(), cases)


if __name__ == '__main__':
    print(','.join(select(sys.argv[1])))
