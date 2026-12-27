# SPDX-License-Identifier: Apache-2.0
"""Verify Terraform's signed installs; never configure a provider or use live state."""
import argparse
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import urllib.request

PINS = Path(__file__).with_name('pins.json')
# Imports and saved plans apply the same decisions.
DECISIONS = Path(__file__).parents[2] / 'internal/credentials/sensitive.json'


def catalog(source):
    with urllib.request.urlopen(f'https://registry.terraform.io/v1/providers/{source}/versions', timeout=60) as response:
        return {entry['version']: entry['protocols'] for entry in json.load(response)['versions']}


def exported_schema(terraform, source, version, mirror=None):
    name = source.split('/')[1]
    with tempfile.TemporaryDirectory() as work:
        root = Path(work)
        # Neither a user provider cache nor a user CLI configuration belongs in this test.
        env = dict(HOME=work, PATH='/usr/bin:/bin', CHECKPOINT_DISABLE='1', TF_IN_AUTOMATION='1')
        config = {'terraform': {'required_providers': {name: {'source': source, 'version': '=' + version}}}}
        (root / 'main.tf.json').write_text(json.dumps(config))

        def run(*args):
            return subprocess.run([terraform, *args], check=True, env=env, cwd=root,
                                  stdout=subprocess.PIPE, timeout=300).stdout

        run('init', '-backend=false', '-input=false', '-no-color')
        run('validate', '-no-color')
        schema = json.loads(run('providers', 'schema', '-json'))['provider_schemas']
        address = 'registry.terraform.io/' + source.lower()
        if set(schema) != {address}:
            raise ValueError(f'{source}: wrong registry publisher')
        if mirror:
            directory = Path(address) / version
            shutil.copytree(root / '.terraform/providers' / directory, mirror / directory)
        return schema[address]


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


def main():
    pins = json.loads(PINS.read_text())
    decisions = json.loads(DECISIONS.read_text())
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('inventory', type=Path)
    parser.add_argument('--provider', choices=sorted(pins))
    parser.add_argument('--candidate', help='also compare this exact upstream release with the selected primary pin')
    parser.add_argument('--mirror', type=Path, help='retain verified primary binaries for offline functional tests')
    args = parser.parse_args()
    if args.candidate and not args.provider:
        parser.error('--candidate requires --provider')
    inventory = json.loads(args.inventory.read_text())
    conditions = json.loads(args.inventory.with_name('conditions.json').read_text())
    if inventory.keys() != pins.keys():
        parser.error('regenerate the inventory from the full command registry')
    terraform = shutil.which('terraform')
    if not terraform:
        parser.error('terraform must be installed')
    failures = []
    for name in ([args.provider] if args.provider else sorted(pins)):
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
        for version in sorted(set(versions.values())):
            if protocols[version] not in releases.get(version, []):
                raise ValueError(f'{source} {version}: missing pinned protocol {protocols[version]}')
            types = types_for_version(pin, versions, version)
            primary = version == pin['version']
            print(source, version, len(types), 'managed types', flush=True)
            schema = exported_schema(terraform, source, version, args.mirror if primary else None)
            sensitive.update(sensitive_paths(schema, types))
            schemas.append(schema)
            errors = list(verify(schema, types))
            failures.extend(f'{source} {version}: {err}' for err in errors)
            if args.candidate and primary and not errors:
                if not re.fullmatch(r'[0-9]+\.[0-9]+\.[0-9]+', args.candidate) or not set(releases.get(args.candidate, [])) & {'5.0', '6.0'}:
                    raise ValueError('candidate must be a published stable v5/v6 protocol provider')
                candidate = exported_schema(terraform, source, args.candidate)
                failures.extend(f'{source} {args.candidate}: {err}' for err in verify(candidate, types, schema))
        failures.extend(f'{source}: {err}' for err in decision_errors(decisions, name, sensitive, schemas))
        failures.extend(f'{source}: {err}' for err in condition_errors(conditions, versions, schemas))
    if failures:
        raise SystemExit('\n'.join(failures))


if __name__ == '__main__':
    main()
