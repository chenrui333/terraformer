# SPDX-License-Identifier: Apache-2.0
"""Shared PAN-OS XML API server for exact v2 configuration fixtures."""
from urllib.parse import parse_qs


HOST = 'firewall.example.test'
KEY = 'panos-local-fixture-key'
SECRET = 'fixture-device-secret'
DEVICE = "/config/devices/entry[@name='localhost.localdomain']"
MISSING = '<response status="success" code="7"><result/></response>'


def operation(path, body):
    fields = parse_qs(body.decode())
    if path == '/api' and fields.get('type') == ['config'] and fields.get('action') == ['get']:
        return fields['xpath'][0]
    return path


def named(path, name):
    return f"{path}[@name='{name}']"


def entry(name, body, attributes=''):
    return f'<entry name="{name}"{attributes}>{body}</entry>'


def members(tag, *names):
    return f'<{tag}>' + ''.join(f'<member>{name}</member>' for name in names) + f'</{tag}>'


def present(value):
    """Remove the inactive attributes that Terraform stores as null."""
    if isinstance(value, dict):
        return {key: present(field) for key, field in value.items() if field is not None}
    if isinstance(value, list):
        return [present(item) for item in value]
    return value


def build(provider, args, model, location, objects, skipped=(), incomplete=(), lists=()):
    """Build a case from {(type, xpath, name): (xml, attributes)}.

    Skipped entries are listed but have no provider read. Incomplete entries
    have one, because only the refreshed state shows a missing default.
    Routes are listed by their virtual router and have only a read of their own.
    """
    listed, reads, checked, expected, wanted = {}, {}, {}, {}, {}
    for (kind, path, name), (xml, attributes) in objects.items():
        parent = attributes.get('virtual_router')
        if not parent:
            listed.setdefault(path, []).append(entry(name, xml))
        reads[named(path, name)] = entry(name, xml)
        # Two routers can hold routes with the same name.
        label = f'{parent}/{name}' if parent else name
        expected.setdefault(kind, []).append(label)
        wanted[kind, label] = {'name': name, **attributes}
    for path, name, xml in incomplete:
        listed.setdefault(path, []).append(entry(name, xml))
        checked[named(path, name)] = entry(name, xml)
    for path, xml in skipped:
        listed.setdefault(path, []).append(xml)
    listed = {path: ''.join(entries) for path, entries in listed.items()} | dict(lists)

    def route(method, host, path, query, headers, body):
        fields = parse_qs(body.decode())
        if method != 'POST' or host != HOST or path != '/api':
            return None
        if fields.get('key') != [KEY] and headers.get('X-PAN-KEY') != KEY:
            return None
        xpath = operation(path, body)
        if fields.get('type') == ['op'] and '<system>' in fields['cmd'][0]:
            data = f'<system><model>{model}</model><sw-version>11.1.0</sw-version></system>'
        elif xpath in reads:
            data = reads[xpath]
        elif xpath in checked:
            data = checked[xpath]
        elif xpath in listed:
            data = listed[xpath]
        else:
            return None
        if data == MISSING:
            return 200, data, {'Content-Type': 'text/xml'}
        return 200, f'<response status="success" code="19"><result>{data}</result></response>', {'Content-Type': 'text/xml'}

    def identity(kind, attrs):
        actual = present(attrs)
        found = actual.pop('location')
        parent = actual.get('virtual_router')
        label = f"{parent}/{actual['name']}" if parent else actual['name']
        want = wanted.get((kind, label))
        if want is None:
            raise RuntimeError(f'unexpected {kind} {label}')
        want = dict(want)
        if found != want.pop('location', location) or 'id' in attrs:
            raise RuntimeError(f'wrong {kind} {label} location: {found}')
        if actual != want:
            raise RuntimeError(f'wrong {kind} {label}: {actual} instead of {want}')
        return label

    return {
        'hosts': [HOST], 'env': {'PANOS_HOSTNAME': HOST, 'PANOS_API_KEY': KEY}, 'sensitive': [KEY, SECRET],
        'args': [provider, '--panos-v2', *args],
        'operation': operation, 'route': route, 'identity': identity,
        # Only an import reads the incomplete entries. No plan contains them.
        'discovery': [*listed, *checked], 'reads': list(reads),
        'expected': {kind: sorted(names) for kind, names in expected.items()},
    }
