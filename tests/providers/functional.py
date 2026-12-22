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
import ssl
import subprocess
import tempfile
import threading
from urllib.parse import parse_qs, unquote, urlsplit


BIN = Path('/tools')
DENIED = 'fixture-denied-body-not-for-logs'


def fixture(key):
    module = 'google' if key == 'google-beta' else key
    return importlib.import_module(module + '_case').case(key.split('_', 1)[0])


@contextmanager
def serve(case):
    if 'serve' in case:
        with case['serve'](BIN, DENIED) as server:
            yield server
        return

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def respond(self):
            url = urlsplit(self.path)
            host = self.headers['Host'].split(':')[0].lower()
            path = unquote(url.path)
            # AWS JSON APIs share POST /. Distinguish discovery and read
            # actions from each other and from STS credential validation.
            operation = self.headers.get('X-Amz-Target', path)
            body = self.rfile.read(int(self.headers.get('Content-Length', '0')))
            if host.endswith('.amazonaws.com') and operation == '/' and body.startswith(b'Action='):
                operation = parse_qs(body).get(b'Action', [b'/'])[0].decode('ascii')
            if 'operation' in case:
                operation = case['operation'](path, body)
            if 'request_name' in case:
                # Some APIs distinguish operations only by virtual host and query.
                operation = case['request_name'](host, path, parse_qs(url.query, keep_blank_values=True))
            self.server.requests.append(operation)
            deny = self.server.deny
            if operation == deny if isinstance(deny, str) else deny and operation in case['discovery']:
                response = (403, {'error': DENIED, 'message': DENIED, 'errors': [{'reason': DENIED}]})
                if 'denied' in case:
                    response = case['denied'](DENIED)
            else:
                response = case['route'](self.command, host, path, parse_qs(url.query, keep_blank_values=True),
                                         self.headers, body)
            if response is None:
                print('unhandled:', self.command, host, operation, flush=True)
                response = (404, {'message': 'fixture route not found'})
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

        do_GET = do_HEAD = do_POST = do_LIST = do_PUT = do_OPTIONS = respond

    # Non-HTTP fixtures can speak their own protocol on the same TLS socket.
    with ThreadingHTTPServer(('127.0.0.1', 443), case.get('handler', Handler)) as server:
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(BIN / 'cert.pem', BIN / 'key.pem')
        server.socket = tls.wrap_socket(server.socket, server_side=True)
        server.requests = []
        server.deny = False
        thread = threading.Thread(target=server.serve_forever)
        thread.start()
        try:
            yield server
        finally:
            server.shutdown()
            thread.join()


def files_under(root):
    return {p.relative_to(root): sha256(p.read_bytes()).hexdigest() for p in root.rglob('*')
            if p.is_file() and '.terraform' not in p.parts and not p.name.endswith('.lock')}


def qualify(key, case, root, server):
    env = {'HOME': str(root), 'PATH': '/tools:/usr/bin:/bin', 'GOMAXPROCS': '2',
           'SSL_CERT_FILE': '/tools/cert.pem', 'CHECKPOINT_DISABLE': '1', 'TF_IN_AUTOMATION': '1'}
    for name, text in case.get('files', {}).items():
        (root / name).write_text(text)
    env.update({k: v.replace('{work}', str(root)) for k, v in case['env'].items()})
    mirror = BIN / 'mirror'
    config = root / 'terraform.rc'
    config.write_text(f'provider_installation {{\n  filesystem_mirror {{ path = "{mirror}" }}\n}}\n')
    env['TF_CLI_CONFIG_FILE'] = str(config)
    (root / '.terraform').mkdir()
    (root / '.terraform/providers').symlink_to(mirror, target_is_directory=True)
    protected = [token.encode() for token in [DENIED, *case.get('sensitive', [])]]

    def check(data, stage):
        if any(secret in data for secret in protected):
            raise RuntimeError(f'credential or remote response leaked into {stage}')

    def run(directory, *args, expect_failure=False):
        proc = subprocess.run(args, cwd=directory, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                              timeout=120)
        check(proc.stdout, args[0])
        if (proc.returncode != 0) != expect_failure:
            print(proc.stdout.decode(errors='replace')[-2800:])
            raise RuntimeError(f'{args[0]} {args[1]} exited {proc.returncode}')
        return proc.stdout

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
    states = sorted(generated.rglob('terraform.tfstate'))
    for state in states:
        for resource in json.loads(state.read_text())['resources']:
            if resource['mode'] == 'managed':
                for instance in resource['instances']:
                    attrs = instance['attributes']
                    ids[resource['type']].append(case['identity'](resource['type'], attrs) if 'identity' in case else attrs['id'])
    observed = {typ: sorted(values) for typ, values in ids.items()}
    if not observed or observed != case['expected']:
        raise RuntimeError(f'wrong identities: {observed}')
    before = files_under(generated)
    for name in before:
        check((generated / name).read_bytes(), str(name))
    for index, denied in enumerate(case.get('deny_individually', [True])):
        server.deny = denied
        server.requests.clear()
        report = f'failure-{index}.json'
        run(root, *args, '--report=' + report, expect_failure=True)
        check((root / report).read_bytes(), 'failure report')
        required = case['discovery'] if denied is True else [denied]
        if not set(required).intersection(server.requests) or files_under(generated) != before:
            raise RuntimeError(f'denied discovery did not preserve inventory: {denied}')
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
        require(case['reads'])
    print('PASS', key, json.dumps(observed, sort_keys=True), flush=True)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('providers', nargs='+')
    parser.add_argument('--hosts', action='store_true')
    args = parser.parse_args()
    if args.hosts:
        print(*sorted({host for key in args.providers for host in fixture(key)['hosts']}), sep='\n')
        return
    if set(os.listdir('/sys/class/net')) != {'lo'}:
        raise SystemExit('Run in a network-isolated container; refusing external interfaces')
    failures = []
    for key in args.providers:
        case = fixture(key)
        with tempfile.TemporaryDirectory() as work, serve(case) as server:
            try:
                qualify(key, case, Path(work), server)
            except (RuntimeError, KeyError, OSError, subprocess.TimeoutExpired) as exc:
                print('FAIL', key, exc, 'requests:', server.requests[:25], flush=True)
                failures.append(key)
    if failures:
        raise SystemExit('Failed providers: ' + ', '.join(failures))


if __name__ == '__main__':
    main()
