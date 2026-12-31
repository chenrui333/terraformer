# SPDX-License-Identifier: Apache-2.0
"""Run real interpreters and plugins inside the loopback-only fixture container."""
import argparse
from collections import defaultdict
from contextlib import contextmanager
from hashlib import sha256
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import importlib
import json
import os
from pathlib import Path
import shutil
import ssl
import subprocess
import sys
import tempfile
import threading
import time
from urllib.parse import parse_qs, unquote, urlsplit

from qualify import PINS, version_for_case


BIN = Path('/tools')
PORT = 443
DENIED = 'fixture-denied-body-not-for-logs'


def select(selectors):
    """List the cases for a publisher type, a type_family case, an exact =case or all."""
    available = {path.stem.removesuffix('_case') for path in Path(__file__).parent.glob('*_case.py')}
    available.update({'google-beta', 'kubernetes'})  # Kubernetes runs together with Helm.
    selected = []
    for selector in selectors:
        name = 'kubernetes' if selector == 'helm' else selector
        matched = sorted(case for case in available if name in ('all', case, case.split('_')[0], '=' + case))
        if not matched:
            raise SystemExit(f'No functional fixture for {selector}')
        selected += matched
    return list(dict.fromkeys(selected))


def fixture(key):
    module = 'google' if key == 'google-beta' else key
    return importlib.import_module(module + '_case').case(key.split('_', 1)[0])


class FixtureServer(ThreadingHTTPServer):
    """Record the log a case is judged on: requests served and requests refused."""

    def __init__(self, handler, discovery):
        super().__init__(('127.0.0.1', PORT), handler)
        self.discovery = discovery
        self.requests = []
        self.unhandled = []
        self.deny = False  # True for all discovery, or one operation

    def denies(self, operation):
        return self.deny == operation or (self.deny is True and operation in self.discovery)

    def handle_error(self, request, client_address):
        # A client may hang up at any time. Anything else is a request that a
        # fixture could not interpret, and the client saw only a lost connection.
        error = sys.exception()
        if not isinstance(error, OSError):
            self.unhandled.append(f'{type(error).__name__}: {error}')


def denial(host, body):
    """Use each AWS protocol's real error code: importers may special-case it."""
    if not host.endswith('.amazonaws.com'):
        return 403, {'error': DENIED, 'message': DENIED, 'errors': [{'reason': DENIED}]}
    labels = host.split('.')
    xml = {'Content-Type': 'text/xml'}
    if 'ec2' in labels:
        return 403, (f'<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>{DENIED}</Message>'
                     '</Error></Errors><RequestID>fixture</RequestID></Response>'), xml
    error = f'<Error><Code>AccessDenied</Code><Message>{DENIED}</Message></Error>'
    if 's3' in labels:
        return 403, error, xml
    if body.startswith(b'Action=') or labels[0] in ('cloudfront', 'route53'):
        return 403, f'<ErrorResponse>{error}<RequestId>fixture</RequestId></ErrorResponse>', xml
    return (403, {'__type': 'AccessDeniedException', 'message': DENIED},
            {'X-Amzn-ErrorType': 'AccessDeniedException'})


@contextmanager
def serve(case):
    if 'serve' in case:
        with case['serve'](BIN, DENIED) as server:
            yield server
        return

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def send_error(self, code, message=None, explain=None):
            # Reached for methods without a handler, such as DELETE.
            self.server.unhandled.append(self.requestline)
            super().send_error(code, message, explain)

        def respond(self):
            url = urlsplit(self.path)
            host = self.headers['Host'].split(':')[0].lower()
            path = unquote(url.path)
            query = parse_qs(url.query, keep_blank_values=True)
            # AWS JSON and Tencent APIs share POST /. Distinguish discovery and
            # read actions from each other and from STS credential validation.
            operation = self.headers.get('X-Amz-Target') or self.headers.get('X-TC-Action', path)
            body = self.rfile.read(int(self.headers.get('Content-Length', '0')))
            if host.endswith('.amazonaws.com') and operation == '/' and body.startswith(b'Action='):
                operation = parse_qs(body).get(b'Action', [b'/'])[0].decode('ascii')
            if 'operation' in case:
                operation = case['operation'](path, body)
            if 'request_name' in case:
                # Some APIs distinguish operations only by virtual host and query.
                operation = case['request_name'](host, path, query)
            self.server.requests.append(operation)
            if self.server.denies(operation):
                response = case['denied'](DENIED) if 'denied' in case else denial(host, body)
            else:
                response = case['route'](self.command, host, path, query, self.headers, body)
                # Fixtures answer absence with an explicit 404. No route, or a
                # rejected credential, means an unmodelled request.
                if response is None or response[0] in (401, 403):
                    self.server.unhandled.append(f'{self.command} {host} {operation}')
                response = response or (404, {'message': 'fixture route not found'})
            status, data, *headers = response
            if not isinstance(data, (bytes, str)):
                data = json.dumps(data)
            if isinstance(data, str):
                data = data.encode()
            self.send_response(status)
            for key, value in {'Content-Type': 'application/json', **(headers[0] if headers else {})}.items():
                self.send_header(key, value)
            self.send_header('Content-Length', str(len(data)))
            self.end_headers()
            if self.command != 'HEAD':
                self.wfile.write(data)

        do_GET = do_HEAD = do_POST = do_LIST = do_PUT = do_PATCH = do_OPTIONS = respond

    # Non-HTTP fixtures can speak their own protocol on the same TLS socket.
    with FixtureServer(case.get('handler', Handler), case['discovery']) as server:
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(BIN / 'cert.pem', BIN / 'key.pem')
        server.socket = tls.wrap_socket(server.socket, server_side=True)
        thread = threading.Thread(target=server.serve_forever)
        thread.start()
        try:
            yield server
        finally:
            server.shutdown()
            thread.join()


def generated_hcl(root):
    return {p.relative_to(root).as_posix(): p.read_text() for p in sorted(root.rglob('*.tf'))
            if '.terraform' not in p.parts}


def files_under(root):
    return {p.relative_to(root): sha256(p.read_bytes()).hexdigest() for p in root.rglob('*')
            if p.is_file() and '.terraform' not in p.parts and not p.name.endswith('.lock')}


def documented(case, name):
    """Read an opt-out, which must explain each exception."""
    entries = case.get(name, {})
    if not isinstance(entries, dict) or any(not isinstance(reason, str) or not reason.strip()
                                            for reason in entries.values()):
        raise RuntimeError(f'{name} must give a reason for every entry')
    return entries


def individual_denials(case):
    """Deny each discovery operation alone unless the case explains why not."""
    exempt = documented(case, 'deny_exempt')
    if unknown := set(exempt).difference(case['discovery']):
        raise RuntimeError(f'deny_exempt names undeclared discovery: {sorted(unknown)}')
    # A case can add operations outside its required discovery, not remove any.
    single = dict.fromkeys([*case['discovery'], *case.get('deny_individually', [])])
    return [operation for operation in single if operation is not True and operation not in exempt]


def mirror_for(key):
    """An opt-in case needs another version of its plugin, from a mirror of its own."""
    pin = json.loads(PINS.read_text()).get(key.split('_')[0])
    return BIN / ('mirror-opt-in' if pin and version_for_case(pin, key) != pin['version'] else 'mirror')


ACCEPTABLE = {'credential', 'not-ready', 'operator-input', 'unsupported'}


def check_strict(case, root, run, check, args, observed, server):
    """--strict publishes the default output or nothing, and says why."""
    want = published(root / 'generated')
    exempt = documented(case, 'strict_exempt')

    def attempt(name, *extra):
        fresh, report = root / name, root / f'{name}.json'
        server.requests.clear()  # some fixtures refuse to serve a page twice
        code = run(root, *args, *extra, '--strict', '--report-format=outcome', f'--report={report}',
                   f'--path-output={fresh}', allow=(0, 8))
        check(report.read_bytes(), 'outcome')
        outcome = json.loads(report.read_text())
        rows = [row for scope in outcome['scopes'] for part in [scope, *scope['services']] for row in part['reasons']]
        blocking = {row['code'] for row in rows if not row['expected'] and not row['accepted']}
        output = published(fresh) if fresh.exists() else {}
        if (code == 0) != (not blocking) or outcome['published'] != (code == 0):
            raise RuntimeError(f'{name}: exit {code} with {sorted(blocking)}')
        if code == 8 and fresh.exists() and files_under(fresh):
            raise RuntimeError(f'{name}: a refused import published files')
        if code == 0 and not extra_filters(extra) and output != want:
            changed = sorted(p for p in output.keys() | want.keys() if output.get(p) != want.get(p))
            raise RuntimeError(f'{name}: strict output differs: {changed}')
        text = json.dumps(outcome)
        # A region that the case asks for is no secret, also if an object has its name as ID.
        if shown := [i for values in observed.values() for i in values
                     if len(str(i)) > 8 and str(i) in text and f'--regions={i}' not in args]:
            raise RuntimeError(f'{name}: the outcome names {shown[:3]}')
        return outcome, rows, blocking

    outcome, rows, blocking = attempt('strict')
    imported = sum(scope['counts']['imported'] for scope in outcome['scopes'])
    if not blocking and imported != sum(map(len, observed.values())):
        raise RuntimeError(f'the outcome counts {imported} imported resources')
    if unknown := blocking - ACCEPTABLE - set(exempt):
        raise RuntimeError(f'strict import is blocked by {sorted(unknown)}: '
                           + json.dumps([row for row in rows if row['code'] in unknown]))
    if unused := set(exempt) - blocking:
        raise RuntimeError(f'strict_exempt is stale: {sorted(unused)}')
    if blocking and not exempt:
        _, _, left = attempt('accepted', '--strict-accept=' + ','.join(sorted(blocking)))
        # Nobody knows what an unread list contains, unless it needs a filter.
        unread = {row['code'] for row in rows if row['unread_lists'] and row['code'] != 'operator-input'}
        if left != blocking & unread:
            raise RuntimeError(f'did not accept {sorted(left ^ blocking & unread)}')
    if 'outcome' in case:
        got = {(row['code'], row.get('type', '')): row['objects'] + row['unread_lists'] for row in rows}
        if got != case['outcome']:
            raise RuntimeError(f'wrong outcome: {got}')
    if 'missing_filter' in case:
        outcome, rows, blocking = attempt('missing', '--filter=' + case['missing_filter'])
        if outcome['not_found'] != 1 or 'not-found' not in blocking:
            raise RuntimeError(f'a missing ID was not reported: {rows}')
    print('STRICT', json.dumps(sorted({(row['code'], row.get('type', '')) for row in rows})), flush=True)


def check_adoption(case, root, run, states):
    """Every block that adopt proposes from a real scan must plan clean."""
    wanted = case['adopt']  # Inventory key by type and state ID.
    region = next((arg.removeprefix('--regions=') for arg in case['args'] if arg.startswith('--regions=')), 'global')
    kinds = sorted({kind for kind, _ in wanted} | set(case.get('adopt_parents', [])))
    # Discovery reads other pages and filters than an import does.
    imported, case['route'] = case['route'], case.get('inventory_route', case['route'])
    try:
        output = run(root, 'terraformer', 'inventory', 'aws', f'--region={region}', '--types=' + ','.join(kinds),
                     *case.get('adopt_flags', []))
    finally:
        case['route'] = imported
    inventory = root / 'inventory.json'
    inventory.write_bytes(next(line for line in output.splitlines() if line.startswith(b'{"version"')))
    account = json.loads(inventory.read_bytes())['account']
    found = set()
    for index, state in enumerate(states):
        chosen = {}
        for resource in json.loads(state.read_bytes())['resources']:
            for instance in resource['instances']:
                target = resource['type'], instance['attributes'].get('id')  # Newer types have no ID.
                if resource['mode'] == 'managed' and target in wanted:
                    chosen[resource['type'], resource['name']] = wanted[target]
                    found.add(target)
        for verb in ('import', 'moved'):
            picked = {address: key for address, key in chosen.items()
                      if verb == 'moved' or address[0] not in case.get('adopt_moves_only', ())}
            if not picked:
                continue
            work = root / f'adopt-{verb}-{index}'
            shutil.copytree(state.parent, work, ignore=shutil.ignore_patterns('.terraform*'))
            suffix = '' if verb == 'import' else '_moved'
            if verb == 'import':
                data = json.loads((work / state.name).read_bytes())
                data['resources'] = [r for r in data['resources'] if (r['type'], r['name']) not in picked]
                (work / state.name).write_text(json.dumps(data))
            args = [f'--target=1:{kind}.{name}{suffix}={key}' for (kind, name), key in picked.items()]
            report = run(work, 'terraformer', 'adopt', f'--inventory={inventory}', f'--state={state.name}',
                         f'--bind=1:aws:{account}:{region}', '--format=json', *args)
            findings = [f for f in json.loads(report[report.index(b'{'):])['findings'] if f.get('target_state')]
            blocks = [finding.get('block', '') for finding in findings]
            if len(blocks) != len(picked) or not all(block.startswith(verb) for block in blocks):
                raise RuntimeError(f'adopt withheld {verb} blocks: {findings}')
            for path in work.glob('*.tf') if suffix else ():
                text = path.read_text()
                for kind, name in picked:
                    text = text.replace(f'"{kind}" "{name}"', f'"{kind}" "{name}{suffix}"')
                    text = text.replace(f'{kind}.{name}.', f'{kind}.{name}{suffix}.')
                path.write_text(text)
            (work / 'adopt.tf').write_text('\n'.join(blocks))
            for cli in ('terraform', 'tofu'):
                run(work, cli, 'init', '-input=false', '-no-color', '-backend=false')
                run(work, cli, 'plan', '-input=false', '-no-color', '-out=adopt.plan')
                # This includes every value that the provider refreshed, also secret ones.
                shown = run(work, cli, 'show', '-json', 'adopt.plan', private=True)
                plan = json.loads(next(line for line in shown.splitlines() if line.startswith(b'{')))
                check_adopted(cli, verb, plan, picked, suffix, case)
    if missing := set(wanted) - found:
        raise RuntimeError(f'no generated configuration for {sorted(missing)}')
    print('ADOPT', json.dumps(sorted({kind for kind, _ in wanted})), flush=True)


def check_adopted(cli, verb, plan, picked, suffix, case):
    """Require one import or move for each block, and no change of any object."""
    done, problems = set(), []
    for entry in plan['resource_changes']:
        change, address = entry['change'], (entry['type'], entry['name'].removesuffix(suffix))
        if change.get('importing') if verb == 'import' else entry.get('previous_address'):
            done.add(address)
        before, after = change['before'] or {}, change['after'] or {}
        changed = {name for name in before.keys() | after.keys() if before.get(name) != after.get(name)}
        changed |= {name for name, unknown in (change.get('after_unknown') or {}).items() if unknown is True}
        allowed = case.get('adopt_state_only', {}).get(entry['type'], set()) if verb == 'import' else set()
        if change['actions'] not in (['no-op'], ['update'], ['read']) or changed and changed != allowed:
            problems.append(f"{entry['address']}: {change['actions']} {sorted(changed)}")
    if problems or done != set(picked):
        raise RuntimeError(f'{cli} does not plan the {verb} blocks clean: {problems}; missing {sorted(set(picked) - done)}')


def extra_filters(extra):
    return any(arg.startswith('--filter') for arg in extra)


def published(root):
    return {p.relative_to(root).as_posix(): p.read_bytes() for p in sorted(root.rglob('*'))
            if p.is_file() and p.suffix in ('.tf', '.tfstate') and '.terraform' not in p.parts}


def prepare(key, case, root):
    """Return the whole environment of a run, with one mirror and no network."""
    env = {'HOME': str(root), 'PATH': f'{BIN}:/usr/bin:/bin', 'GOMAXPROCS': '2',
           'SSL_CERT_FILE': '/tools/cert.pem', 'CHECKPOINT_DISABLE': '1', 'TF_IN_AUTOMATION': '1'}
    for name, text in case.get('files', {}).items():
        (root / name).write_text(text)
    env.update({k: v.replace('{work}', str(root)) for k, v in case['env'].items()})
    mirror = mirror_for(key)
    config = root / 'terraform.rc'
    config.write_text(f'provider_installation {{\n  filesystem_mirror {{ path = "{mirror}" }}\n}}\n')
    env['TF_CLI_CONFIG_FILE'] = str(config)
    (root / '.terraform').mkdir()
    (root / '.terraform/providers').symlink_to(mirror, target_is_directory=True)
    return env


def qualify(key, case, root, server):
    probes = documented(case, 'optional_probes')
    single_denials = individual_denials(case)
    env = prepare(key, case, root)
    protected = [token.encode() for token in [DENIED, *case.get('sensitive', [])]]

    def check(data, stage):
        if any(secret in data for secret in protected):
            raise RuntimeError(f'credential or remote response leaked into {stage}')

    def run(directory, *args, expect_failure=False, allow=(), private=False):
        proc = subprocess.run(args, cwd=directory, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                              timeout=120)
        if not private:
            check(proc.stdout, args[0])
        # A crash or signal is also nonzero, but it is not a handled denial.
        if proc.returncode != int(expect_failure) and proc.returncode not in allow:
            print(proc.stdout.decode(errors='replace')[-2800:])
            raise RuntimeError(f'{args[0]} {args[1]} exited {proc.returncode}')
        return proc.returncode if allow else proc.stdout

    def require(paths):
        missing = set(paths).difference(server.requests)
        if missing:
            raise RuntimeError(f'missing API requests: {sorted(missing)}; received {server.requests[:30]}')

    args = ['terraformer', 'import', *case['args'], '--connect=false', '--verbose']
    generated = root / 'generated'
    run(root, *args, '--report=success.json')
    require(case['discovery'] + case['reads'])
    check((root / 'success.json').read_bytes(), 'report')
    ids = defaultdict(list)
    imports = case.get('imports', {})
    addresses = {}
    states = sorted(generated.rglob('terraform.tfstate'))
    for state in states:
        for resource in json.loads(state.read_text())['resources']:
            if resource['mode'] == 'managed':
                for instance in resource['instances']:
                    attrs = instance['attributes']
                    ids[resource['type']].append(case['identity'](resource['type'], attrs) if 'identity' in case else attrs['id'])
                    if imports and (target := (resource['type'], attrs['id'])) in imports:
                        addresses[target] = (state.parent, resource['name'])
    if addresses.keys() != imports.keys():
        raise RuntimeError('missing generated address for provider import check')
    observed = {typ: sorted(values) for typ, values in ids.items()}
    if not observed or observed != case['expected']:
        raise RuntimeError(f'wrong identities: {observed}')
    before = files_under(generated)
    for name in before:
        check((generated / name).read_bytes(), str(name))
    # Optional and computed arguments can disappear from HCL and still plan
    # clean, so a case can check the configuration itself.
    if 'check_hcl' in case:
        case['check_hcl'](generated_hcl(generated))
    problems = []

    def deny(denied, label, report, *extra):
        server.deny = denied
        server.requests.clear()
        try:
            run(root, *args, *extra, '--report=' + report, expect_failure=True)
            data = (root / report).read_bytes()
            check(data, 'failure report')
            statuses = {event['status'] for event in json.loads(data)['events']}
            if 'failed' not in statuses or 'panic' in statuses:
                raise RuntimeError(f'report does not record a handled failure: {sorted(statuses)}')
        except (RuntimeError, OSError) as exc:
            problems.append(f'denied {label}: {exc}')
        if not set(case['discovery'] if denied is True else [denied]).intersection(server.requests):
            problems.append(f'denied {label}: never requested')

    # Losing all access must keep the published inventory.
    deny(True, 'all discovery', 'failure.json')
    if files_under(generated) != before:
        raise RuntimeError('; '.join([*problems, 'denied discovery did not preserve inventory']))
    # Terraformer also refuses to replace a larger inventory, which would hide
    # an ignored error. Deny each operation without earlier output to compare.
    for index, operation in enumerate(single_denials):
        fresh = root / f'denied-{index}'
        deny(operation, operation, f'failure-{index}.json', f'--path-output={fresh}')
        if fresh.exists() and files_under(fresh):
            problems.append(f'denied {operation}: published {len(files_under(fresh))} files')
    server.deny = False
    # Rediscovery must recover from a denied read, not reuse prior state as
    # evidence of success. Check the manifest, state and HCL before CLI init.
    server.requests.clear()
    run(root, *args, '--report=retry.json')
    require(case['discovery'] + case['reads'])
    check((root / 'retry.json').read_bytes(), 'retry report')
    after = files_under(generated)
    if after != before:
        changed = sorted(name for name in before.keys() | after.keys() if before.get(name) != after.get(name))
        raise RuntimeError(f'rediscovery changed output: {changed}')
    check_strict(case, root, run, check, args, observed, server)
    if files_under(generated) != before:
        raise RuntimeError('strict imports changed the default output')
    if 'other_account' in case:
        original = case['route']
        case['route'] = case['other_account']()
        server.requests.clear()
        try:
            rejected = run(root, *args, '--report=other.json', expect_failure=True)
            check((root / 'other.json').read_bytes(), 'other account report')
            require(case['discovery'] + case['reads'])
            if b'different import scope' not in rejected or files_under(generated) != before:
                raise RuntimeError('equal-sized cross-account replacement was not safely rejected')
        finally:
            case['route'] = original
    for cli in ('terraform', 'tofu'):
        server.requests.clear()
        for state in states:
            run(state.parent, cli, 'init', '-input=false', '-no-color', '-backend=false')
            run(state.parent, cli, 'validate', '-no-color')
            run(state.parent, cli, 'plan', '-input=false', '-no-color', '-detailed-exitcode')
            for name, (edit, text) in case.get('old_states', {}).items():
                older = root / f'{name}-{cli}' / state.parent.name
                shutil.copytree(state.parent, older, symlinks=True)
                edit(older)
                if text not in (plan := run(older, cli, 'plan', '-input=false', '-no-color').decode()):
                    raise RuntimeError(f'{name}: {cli} does not plan {text!r}: {plan[-1500:]}')
        require(case['reads'])
        # Terraformer's refresh uses seeded state. Independently exercise the
        # pinned provider's importer against each fixture in a fresh local state.
        for index, ((kind, state_id), import_id) in enumerate(imports.items()):
            directory, name = addresses[kind, state_id]
            fresh = root / f'import-{cli}-{index}.tfstate'
            run(directory, cli, 'import', '-input=false', '-no-color', f'-state={fresh}',
                f'{kind}.{name}', import_id)
            data = fresh.read_bytes()
            check(data, 'imported state')
            resources = json.loads(data)['resources']
            matches = [instance['attributes'] for resource in resources
                       if resource['mode'] == 'managed' and resource['type'] == kind and resource['name'] == name
                       for instance in resource['instances']]
            if len(matches) != 1 or case['identity'](kind, matches[0]) != state_id:
                raise RuntimeError(f'{cli} imported the wrong {kind} identity')
        if 'check_changes' in case:
            case['check_changes'](cli, run, root, args)
    if 'adopt' in case:
        check_adoption(case, root, run, states)
    # A client can treat an unexpected 404 as an absent optional feature, so
    # every such request from any stage must be modelled or explained.
    if unexpected := sorted(set(server.unhandled).difference(probes)):
        problems.append(f'unhandled requests: {unexpected}')
    if problems:
        raise RuntimeError('; '.join(problems))
    print('PASS', key, json.dumps(observed, sort_keys=True), flush=True)


def report_seconds(key, elapsed):
    print('SECONDS', key, f'{elapsed:.1f}', flush=True)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('providers', nargs='+')
    parser.add_argument('--hosts', action='store_true')
    parser.add_argument('--select', action='store_true')
    args = parser.parse_args()
    if args.select:
        print(*select(args.providers), sep='\n')
        return
    if args.hosts:
        print(*sorted({host for key in args.providers for host in fixture(key)['hosts']}), sep='\n')
        return
    if set(os.listdir('/sys/class/net')) != {'lo'}:
        raise SystemExit('Run in a network-isolated container; refusing external interfaces')
    failures = []
    for key in args.providers:
        started = time.monotonic()
        case = fixture(key)
        with tempfile.TemporaryDirectory() as work, serve(case) as server:
            try:
                qualify(key, case, Path(work), server)
            except (RuntimeError, KeyError, OSError, subprocess.TimeoutExpired) as exc:
                print('FAIL', key, exc, 'requests:', server.requests[:25],
                      'unhandled:', sorted(set(server.unhandled)), flush=True)
                failures.append(key)
        report_seconds(key, time.monotonic() - started)
    if failures:
        raise SystemExit('Failed providers: ' + ', '.join(failures))


if __name__ == '__main__':
    main()
