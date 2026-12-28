# SPDX-License-Identifier: Apache-2.0
"""Verify Terraform's signed installs; never configure a provider or use live state."""
import argparse
from collections import Counter
from functools import partial, reduce
import json
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import urllib.request

import matrix

sys.path.insert(0, str(Path(__file__).parents[1] / 'isolation'))
import run as isolation

PINS = Path(__file__).with_name('pins.json')
# Imports and saved plans apply the same decisions.
DECISIONS = Path(__file__).parents[2] / 'internal/credentials/sensitive.json'
STATE_DECISIONS = Path(__file__).with_name('state.json')
# Imports write an empty value for these arguments, because their provider has another default.
DEFAULTS = Path(__file__).parents[2] / 'terraformutils/argument_defaults.json'
# Synthetic settings. Never put a real credential here.
OFFLINE = Path(__file__).with_name('offline.json')


def catalog(source):
    with urllib.request.urlopen(f'https://registry.terraform.io/v1/providers/{source}/versions', timeout=60) as response:
        return {entry['version']: entry['protocols'] for entry in json.load(response)['versions']}


def exported_schema(terraform, source, version, mirror=None, inspect=None):
    """Download and verify a plugin, which does not start it. Then ask it in a container."""
    name = source.split('/')[1]
    with tempfile.TemporaryDirectory() as work:
        root = Path(work)
        # Neither a user provider cache nor a user CLI configuration belongs in this test.
        env = dict(HOME=work, PATH='/usr/bin:/bin', CHECKPOINT_DISABLE='1', TF_IN_AUTOMATION='1')
        config = {'terraform': {'required_providers': {name: {'source': source, 'version': '=' + version}}}}
        (root / 'main.tf.json').write_text(json.dumps(config))
        subprocess.run([terraform, 'init', '-backend=false', '-input=false', '-no-color'], check=True, env=env, cwd=root,
                       stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, timeout=300)
        asked = isolation.container(
            ['timeout', '300', 'sh', '-ec', 'cd /work; /terraform validate -no-color >&2; exec /terraform providers schema -json'],
            [f'{root}:/work', f'{terraform}:/terraform'], stdout=subprocess.PIPE)
        asked.check_returncode()
        schema = json.loads(asked.stdout)['provider_schemas']
        address = 'registry.terraform.io/' + source.lower()
        if set(schema) != {address}:
            raise ValueError(f'{source}: wrong registry publisher')
        if mirror:
            directory = Path(address) / version
            shutil.copytree(root / '.terraform/providers' / directory, mirror / directory)
        if inspect:
            inspect(root / '.terraform/providers' / address / version)
        return schema[address]


def check_state(binary, name, types, discovery, report, collected, package, part=''):
    """Compare generated configuration and state with a plugin.

    The container has no interface except loopback, so a provider with synthetic
    settings cannot reach its API. An import uses the recorded defaults only with
    the versions that they belong to, also here."""
    plugin, = (file for file in package.glob('*/terraform-provider-*') if file.is_file())
    with tempfile.TemporaryDirectory() as work:
        root = Path(work)
        (root / 'types.json').write_text(json.dumps(sorted(types)))
        (root / 'discovery.json').write_text(json.dumps(discovery))
        process = isolation.container(
            ['/state.test', '-test.run=^TestStateCompatibility$', '-test.v', '-test.timeout=60m'],
            [f'{root}:/work:rw', f'{plugin}:/plugin/{plugin.name}', f'{binary}:/state.test', f"{PINS.parents[2] / 'docs'}:/docs"],
            {'TERRAFORMER_STATE_' + key: value for key, value in {
                'PLUGIN': f'/plugin/{plugin.name}', 'PROVIDER': name, 'VERSION': package.name, 'DOCS': '/docs',
                'SETTINGS': json.dumps(json.loads(OFFLINE.read_text())[name]),
                'TYPES': '/work/types.json', 'DISCOVERY': '/work/discovery.json', 'REPORT': '/work/report.json'}.items()})
        result = (json.loads((root / 'report.json').read_text()) if (root / 'report.json').exists()
                  else {'connection': 'the state check did not finish', 'types': []})
    result = {'provider': name, 'version': package.name, 'exit': process.returncode, **result}
    report.mkdir(parents=True, exist_ok=True)
    (report / f'{name}-{package.name}{part}.json').write_text(json.dumps(result, indent=2))
    collected[package.name] = result


def report_errors(name, version, expected, reports):
    """Reports are evidence only if they have exactly one result for each expected type."""
    for report in reports:
        if report['exit']:
            yield f"{name} {version}: the state check ended with status {report['exit']}"
    results = Counter(result['type'] for report in reports for result in report['types'])
    for kind in sorted(expected | results.keys()):
        if results[kind] != (kind in expected):
            yield f"{name} {version}: {kind}: {results[kind] or 'no'} result{'s' if results[kind] > 1 else ''}{'' if kind in expected else ', but nothing asked for it'}"


def state_errors(table, types, results, stale=True):
    """Fail for a finding or an untested part without a decision, and for a stale decision."""
    found = {}
    for result in results:
        for part in (result.get('findings') or []) + (result.get('untested') or []):
            found[result['type'], f"{part['check']} {part.get('path', '')}".strip()] = part['detail']
    table = {kind: dict(keys) for kind, keys in table.items()}
    # A decision for "*" covers one limit that many types of a provider share.
    shared = table.pop('*', {})
    decided = {(kind, key) for kind, keys in table.items() for key in keys}
    for kind in sorted(set(types) - {result['type'] for result in results}):
        yield f'{kind}: the state check did not finish'
    for kind, key in sorted(found.keys() - decided):
        if key not in shared:
            yield f'{kind}: {key}: {found[kind, key]}'
    if not stale:
        return
    for kind, key in sorted(decided - found.keys()):
        yield f'{kind}: {key}: decision in state.json without a finding'
    for key in sorted(shared.keys() - {key for _, key in found}):
        yield f'*: {key}: decision in state.json without a finding'


def find_defaults(reports, decisions):
    """List the arguments that an import has to write even if they are empty.

    The check asks only the plugins, not the table that imports use. Each provider
    and patch release with the same type has to agree."""
    found = {}
    for name, version, results in reports:
        for result in results:
            decided = decisions.get(name, {}).get(result['type'], {})
            paths = {path for path in result.get('defaults') or [] if f'default {path}' not in decided}
            found.setdefault((result['type'], version), []).append(paths)
    table = {}
    for (kind, version), sets in sorted(found.items()):
        if paths := reduce(set.intersection, sets):
            table.setdefault(kind, {})[version] = sorted(paths)
    return table


def dump_defaults(table):
    return '{\n' + ',\n'.join(f'{json.dumps(kind)}: {json.dumps(versions)}' for kind, versions in sorted(table.items())) + '\n}\n'


def newest_patch(releases, version):
    """Generated files accept later patch releases, but no other version."""
    minor, patch = version.rsplit('.', 1)
    later = [int(other.rsplit('.', 1)[1]) for other in releases if re.fullmatch(re.escape(minor) + r'\.[0-9]+', other)]
    return f'{minor}.{max(later)}' if later and max(later) > int(patch) else None


def changes(before, after, path):
    """Detect removals, type changes and new required inputs, including nested fields."""
    for group in ('attributes', 'block_types'):
        old, new = before.get(group, {}), after.get(group, {})
        for key, item in old.items():
            target = path + '.' + key
            if key not in new:
                if item.get('optional') or item.get('required') or group == 'block_types':
                    yield target + ': removed input'
                continue
            other = new[key]
            if item.get('type') != other.get('type') or item.get('nesting_mode') != other.get('nesting_mode'):
                yield target + ': changed type or nesting'
            if (item.get('optional') or item.get('required')) and not (other.get('optional') or other.get('required')):
                yield target + ': no longer configurable'
            for child in ('block', 'nested_type'):
                if child in item or child in other:
                    left, right = item.get(child, {}), other.get(child, {})
                    if left.get('nesting_mode') != right.get('nesting_mode'):
                        yield target + ': changed nested type'
                    yield from changes(left, right, target)
        for key, item in new.items():
            previous = old.get(key, {})
            if ((item.get('required') and not previous.get('required')) or
                    item.get('min_items', 0) > previous.get('min_items', 0)):
                yield path + '.' + key + ': new required input'


def version_for_case(pin, case):
    # Sibling cases such as <fixture>_empty use the same opt-in version.
    opt = pin.get('opt_in', {})
    if 'fixture' in opt and (case + '_').startswith(opt['fixture'] + '_'):
        return opt['version']
    return pin['version']


def types_for_version(pin, versions, version):
    types = {kind for kind, v in versions.items() if version == v}
    opt = pin.get('opt_in', {})
    if version == opt.get('version'):
        types.update(opt.get('shared_types', []))
    return types


def role_of(pin, version):
    return next((role for role in ('legacy', 'opt_in') if pin.get(role, {}).get('version') == version), 'primary')


def claims_for(pin, version):
    """The types that a functional case reads from an API and plans with this version."""
    opt, claims = pin.get('opt_in', {}), {}
    for kind, claim in pin.get('families', {}).items():
        if version == (opt['version'] if kind in opt.get('types', []) else pin['version']):
            claims[kind] = claim
    if version == opt.get('version'):
        claims.update(opt.get('families', {}))
    return claims


def verify(schema, types, baseline=None):
    managed = schema.get('resource_schemas', {})
    if baseline is not None:
        yield from changes(baseline['provider']['block'], schema['provider']['block'], 'provider')
    for kind in sorted(types):
        block = managed.get(kind, {}).get('block')
        if not isinstance(block, dict):
            yield kind + ': missing managed schema'
        elif baseline is not None:
            yield from changes(baseline['resource_schemas'][kind]['block'], block, kind)


def sensitive_paths(schema, types):
    """List the sensitive values that output could contain, by decision group.

    Configuration and state can have "marked" arguments. Only state can have
    "computed" ones. The step "*" is any key of a map."""
    def walk(block, path):
        for name, item in block.get('attributes', {}).items():
            if item.get('sensitive'):
                if not item.get('write_only'):
                    yield 'marked' if item.get('optional') or item.get('required') else 'computed', path + name
            elif 'nested_type' in item:
                yield from walk(item['nested_type'], path + name + ('.*.' if item['nested_type'].get('nesting_mode') == 'map' else '.'))
        for name, item in block.get('block_types', {}).items():
            yield from walk(item['block'], path + name + ('.*.' if item.get('nesting_mode') == 'map' else '.'))
    for kind in types:
        yield from walk(schema.get('resource_schemas', {}).get(kind, {}).get('block') or {}, kind + '.')


def exists(schema, path):
    """Find an attribute, block or key of a map, given as type.block.name.

    A map of blocks needs the step "*" for its keys."""
    kind, *steps = path.split('.')
    block = schema.get('resource_schemas', {}).get(kind, {}).get('block') or {}
    keyed = False
    for step in steps:
        if keyed != (step == '*'):
            return False
        if keyed:
            keyed = False
            continue
        if step in block.get('block_types', {}):
            item = block['block_types'][step]
            block = item['block']
            keyed = item.get('nesting_mode') == 'map'
        elif step in block.get('attributes', {}):
            item = block['attributes'][step]
            typ = item.get('type')
            while isinstance(typ, list) and typ[0] in ('list', 'set'):
                typ = typ[1]
            if isinstance(typ, list) and typ[0] == 'map':
                return True
            if isinstance(typ, list) and typ[0] == 'object':
                block = {'attributes': {name: {'type': field} for name, field in typ[1].items()}}
                continue
            block = item.get('nested_type', {})
            keyed = block.get('nesting_mode') == 'map'
        else:
            return False
    return True


def decision_errors(table, name, required, schemas):
    # Both Google providers have the same sensitive arguments.
    name = name.removesuffix('-beta')
    marked, computed, unmarked = ({kind + '.' + path for kind, paths in table[group].get(name, {}).items() for path in paths}
                                  for group in ('marked', 'computed', 'unmarked'))
    groups = {'marked': marked, 'computed': computed}
    for group, decided in groups.items():
        found = {path for kind, path in required if kind == group}
        for path in sorted(found - decided - unmarked):
            yield f'{path}: sensitive {group} attribute without a decision in sensitive.json'
        for path in sorted(found & unmarked):
            yield f'{path}: now marked by the provider; move its decision to "{group}"'
        for path in sorted(decided - found - unmarked):
            yield f'{path}: "{group}" decision for an attribute that is no longer sensitive or supported'
    for path in sorted(unmarked):
        if not any(exists(schema, path) for schema in schemas):
            yield f'{path}: decision for an attribute that no longer exists'


def condition_errors(conditions, types, schemas):
    """Find arguments that a credential check names, but no provider version has."""
    for kind in sorted(set(conditions).intersection(types)):
        for path in conditions[kind]:
            if not any(exists(schema, f'{kind}.{path}') for schema in schemas):
                yield f'{kind}.{path}: checked by internal/credentials/conditions.go, but it does not exist'


def judge(pins, inventory, decisions, names, directory):
    """Turn the reports of all runners into one matrix. Each type needs exactly one result."""
    reports = {}
    for file in sorted(directory.glob('*-*.json')):
        report = json.loads(file.read_text())
        if report['provider'] in names:
            reports.setdefault((report['provider'], report['version']), []).append(report)
    record, evidence = {}, []
    for name in names:
        pin, versions, everything, decided = pins[name], inventory[name], [], decisions.get(name, {})
        record[name] = {}
        for version in sorted(set(versions.values())):
            types, parts = types_for_version(pin, versions, version), reports.pop((name, version), [])
            yield from report_errors(name, version, types, parts)
            results = [result for part in parts for result in part['types']]
            connection = max((part['connection'] for part in parts), default='the state check did not finish')
            record[name][role_of(pin, version)] = matrix.release(version, connection, types, results, claims_for(pin, version))
            evidence.append((name, version, results))
            everything.extend(results)
            # The runners note which patch they had to ask about these types, too.
            later = {part['later'] for part in parts if with_defaults(part)}
            if len(later) > 1:
                yield f"{name} {version}: the runners saw different newest patches: {', '.join(sorted(patch or 'none' for patch in later))}; run the check again"
            if later := later - {None}:
                patch, expected = max(later), {result['type'] for part in parts for result in with_defaults(part)}
                parts = reports.pop((name, patch), [])
                yield from report_errors(name, patch, expected, parts)
                newer = {'connection': max((part['connection'] for part in parts), default='the state check did not finish'),
                         'types': [result for part in parts for result in part['types'] if result['type'] in expected]}
                older = {'connection': connection, 'types': [result for result in results if result['type'] in expected]}
                yield from (f'{name} {patch}: {err}' for err in regressions(expected, older, newer, decided))
                evidence.append((name, version, newer['types']))
        yield from (f'{name}: {err}' for err in state_errors(decided, versions, everything))
    for name, version in sorted(reports):
        yield f'{name} {version}: nothing asked for this report'
    print(matrix.summary(record))
    yield from matrix.stale(record, directory)
    old, table = json.loads(DEFAULTS.read_text()), find_defaults(evidence, decisions)
    if set(names) != set(pins):  # The other providers were not checked.
        checked = {kind for name in names for kind in inventory[name]}
        table = {kind: versions for kind, versions in old.items() if kind not in checked} | table
    (directory / DEFAULTS.name).write_text(dump_defaults(table))
    for kind in sorted(old.keys() | table.keys()):
        if old.get(kind) != table.get(kind):
            yield f'{DEFAULTS.name}: {kind}: has {old.get(kind)}, but the plugins need {table.get(kind)}'


def with_defaults(report):
    return [result for result in report['types'] if result.get('defaults')]


def regressions(types, old, new, decisions):
    """A later version may not be worse in any way that the check can see."""
    before, after = ({'provider': {'primary': matrix.release('', report['connection'], types, report['types'], {})}} for report in (old, new))
    yield from matrix.compare(before, after)
    # The matrix does not have the parts that the check could not test at all.
    known = {err.split(': ')[1] + err.split(': ')[0] for err in state_errors(decisions, types, old['types'], stale=False)}
    yield from (err for err in state_errors(decisions, types, new['types'], stale=False)
                if err.split(': ')[1] + err.split(': ')[0] not in known)


def compare_candidate(name, pin, versions, decisions, directory, candidate):
    """The candidate has a folder of its own, because it is no evidence for the pin."""
    types = types_for_version(pin, versions, pin['version'])
    old, new = (json.loads(file.read_text()) for file in (
        directory / f"{name}-{pin['version']}.json", directory / 'candidate' / f'{name}-{candidate}.json'))
    yield from report_errors(name, candidate, types, [new])
    yield from regressions(types, old, new, decisions)


def main():
    isolation.exit_on_signals()
    pins = json.loads(PINS.read_text())
    decisions = json.loads(DECISIONS.read_text())
    state_decisions = json.loads(STATE_DECISIONS.read_text())
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('inventory', type=Path)
    parser.add_argument('--provider', choices=sorted(pins))
    parser.add_argument('--candidate', help='also compare this exact upstream release with the selected primary pin')
    parser.add_argument('--mirror', type=Path, help='retain verified primary binaries for offline functional tests')
    parser.add_argument('--state', type=Path, metavar='TEST_BINARY', help='also check generated configuration and state with this ./cmd test binary')
    parser.add_argument('--state-report', type=Path, default=Path('state-report'), help='directory for the results of --state')
    parser.add_argument('--shard', metavar='I/N', help='run one part and leave the verdict on the state to --combine')
    parser.add_argument('--combine', action='store_true', help='only judge the reports of all parts')
    args = parser.parse_args()
    if args.candidate and not args.provider:
        parser.error('--candidate requires --provider')
    inventory = json.loads(args.inventory.read_text())
    if inventory.keys() != pins.keys():
        parser.error('regenerate the inventory from the full command registry')
    names = [args.provider] if args.provider else sorted(pins)
    if args.combine:
        if failures := list(judge(pins, inventory, state_decisions, names, args.state_report)):
            raise SystemExit('\n'.join(failures))
        return
    conditions, discovery = (json.loads(args.inventory.with_name(file).read_text()) for file in ('conditions.json', 'discovery.json'))
    terraform = shutil.which('terraform')
    if not terraform:
        parser.error('terraform must be installed')
    units = [(name, 1, 1) for name in names]
    if args.shard:
        index, count = map(int, args.shard.split('/'))
        units = matrix.split(names, count)[index - 1]
    failures = []
    for name, part, parts in units:
        pin, versions = pins[name], inventory[name]
        source = pin['source']
        releases = catalog(source)
        protocols = {pin['version']: pin['protocol']}
        for key in ('legacy', 'opt_in'):
            if key in pin:
                protocols[pin[key]['version']] = pin[key].get('protocol', pin['protocol'])
        if not versions or set(versions.values()) != set(protocols):
            raise ValueError(f'{name}: regenerate the inventory after changing pins')
        sensitive, schemas = set(), []
        suffix = f'.{part}' if parts > 1 else ''
        for version in sorted(set(versions.values())):
            if protocols[version] not in releases.get(version, []):
                raise ValueError(f'{source} {version}: missing pinned protocol {protocols[version]}')
            types = types_for_version(pin, versions, version)
            primary = version == pin['version']
            print(source, version, len(types), 'managed types', flush=True)
            state = {}

            def inspect(chosen, directory=args.state_report):
                return args.state and partial(check_state, args.state, name, chosen, discovery, directory, state, part=suffix)

            schema = exported_schema(terraform, source, version, args.mirror if primary else None, inspect(sorted(types)[part - 1::parts]))
            if args.provider:  # small enough to keep, also for tools/aws-gap-inventory
                file = args.state_report / 'schemas' / f'{name}-{version}.json'
                file.parent.mkdir(parents=True, exist_ok=True)
                file.write_text(json.dumps({'format_version': '1.0', 'provider_schemas': {'registry.terraform.io/' + source.lower(): schema}}))
            sensitive.update(sensitive_paths(schema, types))
            schemas.append(schema)
            errors = list(verify(schema, types))
            failures.extend(f'{source} {version}: {err}' for err in errors)
            if args.state:
                found = with_defaults(state[version])
                later = newest_patch(releases, version) if found else None
                file = args.state_report / f'{name}-{version}{suffix}.json'
                file.write_text(json.dumps(state[version] | {'later': later}, indent=2))
                if later:
                    print(source, later, len(found), 'types with defaults', flush=True)
                    exported_schema(terraform, source, later, None, inspect([result['type'] for result in found]))
            if args.candidate and primary and not errors:
                if not re.fullmatch(r'[0-9]+\.[0-9]+\.[0-9]+', args.candidate) or not set(releases.get(args.candidate, [])) & {'5.0', '6.0'}:
                    raise ValueError('candidate must be a published stable v5/v6 protocol provider')
                candidate = exported_schema(terraform, source, args.candidate, None, inspect(types, args.state_report / 'candidate'))
                failures.extend(f'{source} {args.candidate}: {err}' for err in verify(candidate, types, schema))
                if args.state:
                    failures.extend(f'{source} {args.candidate}: {err}' for err in compare_candidate(
                        name, pin, versions, state_decisions.get(name, {}), args.state_report, args.candidate))
        failures.extend(f'{source}: {err}' for err in decision_errors(decisions, name, sensitive, schemas))
        failures.extend(f'{source}: {err}' for err in condition_errors(conditions, versions, schemas))
    if args.state and not args.shard:
        failures.extend(judge(pins, inventory, state_decisions, names, args.state_report))
    if failures:
        raise SystemExit('\n'.join(failures))


if __name__ == '__main__':
    main()
