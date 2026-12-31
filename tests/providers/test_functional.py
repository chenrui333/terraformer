# SPDX-License-Identifier: Apache-2.0
"""Prove that the harness itself rejects lossy imports, using fake binaries."""
import contextlib
import io
from pathlib import Path
import sys
import tempfile
import unittest
from unittest import mock

import functional

# One script acts as Terraformer, Terraform and OpenTofu. MODE selects a bug.
CLI = r'''
import json, os, sys, urllib.request
from pathlib import Path

def get(path, method='GET'):
    request = urllib.request.Request(os.environ['API'] + path, method=method)
    with urllib.request.urlopen(request) as response:
        return json.load(response)

mode = os.environ['MODE']
if Path(sys.argv[0]).name != 'terraformer':
    if sys.argv[1] == 'plan':
        get('/read')
        if mode == 'plan-probe':
            try: get('/optional')
            except OSError: pass
        print('- "gone"' if 'partial' in Path('main.tf').read_text() else 'No changes.')
    sys.exit()
report = next(Path(a.removeprefix('--report=')) for a in sys.argv if a.startswith('--report='))
report.write_text('{"events": []}')
try:
    names = get('/alpha')
except OSError:
    if mode == 'signal':
        os.kill(os.getpid(), 11)
    if mode == 'panic-exit':
        sys.exit(2)
    if mode != 'unreported':
        report.write_text(json.dumps({'events': [{'status': 'panic' if mode == 'panic' else 'failed'}]}))
    raise
try:
    names += get('/beta')
except OSError:
    if mode != 'swallow':
        report.write_text('{"events": [{"status": "failed"}]}')
        raise
get('/read')
if mode in ('probe', 'delete', 'crash', 'reject'):
    try: get('/' + mode, 'DELETE' if mode == 'delete' else 'GET')
    except OSError: pass
parent = next((a.removeprefix('--path-output=') for a in sys.argv if a.startswith('--path-output=')), 'generated')
out = Path(parent) / 'fake'
old = out / 'terraform.tfstate'
if old.exists() and len(json.loads(old.read_text())['resources']) > len(names):
    # Like Terraformer, refuse to replace a larger inventory.
    report.write_text('{"events": [{"status": "failed"}]}')
    sys.exit(1)
strict, code = '--strict' in sys.argv, 0
if strict:
    accept = next((a.removeprefix('--strict-accept=').split(',') for a in sys.argv if a.startswith('--strict-accept=')), [])
    codes = ['credential'] if mode.startswith('skips') else ['permission'] if mode == 'denied-list' else []
    missing = any(a.startswith('--filter=') for a in sys.argv) and mode != 'missing-ignored'
    unread = mode == 'skips-unread'
    rows = [{'code': c, 'type': 'fake', 'expected': False, 'accepted': c in accept and mode not in ('skips-stubborn', 'skips-unread'),
             'objects': int(not unread), 'unread_lists': int(unread)}
            for c in codes + ['not-found'] * missing]
    code = 8 if any(not r['accepted'] for r in rows) else 0
    published = code == 0 or mode == 'skips-published'
    imported = len(names) if published else 0
    report.write_text(json.dumps({'published': code == 0, 'not_found': int(missing), 'scopes': [
        {'scope': names[0] if mode == 'scoped' else 'fake', 'reasons': [], 'counts': {'imported': imported}, 'services': [{'reasons': rows}]}]}))
    if mode == 'skips-exit0':
        code = 0
    if not published:
        sys.exit(code)
out.mkdir(parents=True, exist_ok=True)
state = {'resources': [{'mode': 'managed', 'type': 'fake', 'instances': [{'attributes': {'id': n}}]} for n in names]}
(out / 'terraform.tfstate').write_text(json.dumps(state))
(out / 'main.tf').write_text('' if mode == 'lossy' else 'route = "kept"\n' + '# strict\n' * (strict and mode == 'strict-differs'))
sys.exit(code)
'''


def route(method, host, path, query, headers, body):
    if path == '/crash':
        raise KeyError('fixture bug')
    if path == '/reject':
        return 403, {'message': 'wrong credential'}
    data = {'/alpha': ['a'], '/beta': ['b'], '/read': {}}.get(path)
    return (200, data) if data is not None else None


def check_hcl(files):
    if 'route = "kept"' not in files['fake/main.tf']:
        raise RuntimeError('lost route')


class PlainText:
    """Stand in for the container's certificate: the harness logic is above TLS."""

    def __init__(self, protocol):
        pass

    def load_cert_chain(self, *args):
        pass

    def wrap_socket(self, sock, server_side):
        return sock


class HarnessTest(unittest.TestCase):
    def qualify(self, mode='good', **overrides):
        case = {'args': ['fake'], 'env': {'MODE': mode}, 'expected': {'fake': ['a', 'b']}, 'route': route,
                'discovery': ['/alpha', '/beta'], 'reads': ['/read'], 'check_hcl': check_hcl, **overrides}
        with (tempfile.TemporaryDirectory() as tools, tempfile.TemporaryDirectory() as work,
              mock.patch.multiple(functional, BIN=Path(tools), PORT=0),
              mock.patch.object(functional.ssl, 'SSLContext', PlainText),
              contextlib.redirect_stdout(io.StringIO())):
            for name in ('terraformer', 'terraform', 'tofu'):
                (Path(tools) / name).write_text(f'#!{sys.executable}\n{CLI}')
                (Path(tools) / name).chmod(0o755)
            with functional.serve(case) as server:
                case['env']['API'] = f'http://127.0.0.1:{server.server_address[1]}'
                functional.qualify('fake', case, Path(work), server)

    def rejects(self, message, *args, **overrides):
        with self.assertRaisesRegex(RuntimeError, message):
            self.qualify(*args, **overrides)

    def test_complete_import_passes(self):
        self.qualify()

    def test_strict_imports(self):
        self.qualify('skips', outcome={('credential', 'fake'): 1}, missing_filter='fake=absent')
        self.rejects('exit 0 with .*credential', 'skips-exit0')
        self.rejects('a refused import published files', 'skips-published')
        self.rejects('did not accept|exit', 'skips-stubborn')
        self.qualify('skips-unread', outcome={('credential', 'fake'): 1})
        self.rejects('blocked by .*permission', 'denied-list')
        self.qualify('denied-list', strict_exempt={'permission': 'synthetic optional feature'})
        self.rejects('strict_exempt is stale', strict_exempt={'permission': 'synthetic optional feature'})
        self.rejects('strict output differs', 'strict-differs')
        self.rejects('wrong outcome', 'skips', outcome={})
        self.rejects('a missing ID was not reported', 'missing-ignored', missing_filter='fake=absent')

    def test_strict_report_names_only_the_region_that_was_asked_for(self):
        # The settings of a region have the region as their ID.
        case = {'expected': {'fake': ['b', 'far-west-1']},
                'route': lambda method, host, path, *rest: (200, ['far-west-1']) if path == '/alpha' else route(method, host, path, *rest)}
        self.qualify('scoped', args=['fake', '--regions=far-west-1'], **case)
        self.rejects("the outcome names .*far-west-1", 'scoped', **case)
        self.rejects("the outcome names .*far-west-1", 'scoped', args=['fake', '--regions=far-west-10'], **case)

    def test_lost_configuration(self):
        self.rejects('lost route', 'lossy')

    def test_older_state(self):
        def partial(directory):
            (directory / 'main.tf').write_text('partial')

        self.qualify(old_states={'kept': (lambda directory: None, 'No changes.'), 'lost': (partial, '- "gone"')})
        self.rejects('kept: terraform does not plan .No changes', old_states={'kept': (partial, 'No changes.')})
        self.rejects('lost: terraform does not plan .- "gone"', old_states={'lost': (lambda directory: None, '- "gone"')})

    def test_swallowed_denial(self):
        # The all-denied pass stops at /alpha. Over existing output, the guard
        # against smaller inventories would make this look like a clean denial.
        self.rejects('^denied /beta: terraformer import exited 0; denied /beta: published 2 files$', 'swallow')
        self.rejects('^denied /beta: terraformer import exited 0', 'swallow',
                     discovery=['/beta'])
        self.qualify('swallow', deny_exempt={'/beta': 'synthetic optional feature'})

    def test_narrowed_denials_do_not_hide_a_swallowed_one(self):
        self.rejects('denied /beta', 'swallow', deny_individually=['/alpha'])

    def test_crash_is_not_a_denial(self):
        for mode, message in {'signal': 'exited -11', 'panic-exit': 'exited 2', 'panic': 'handled failure',
                              'unreported': 'handled failure'}.items():
            with self.subTest(mode=mode):
                self.rejects('denied all discovery: .*' + message, mode)

    def test_denial_of_unused_operation(self):
        self.rejects('denied /gamma: .*never requested', deny_individually=['/gamma'])

    def test_unhandled_requests(self):
        for mode, observed in {'probe': 'GET 127.0.0.1 /probe', 'plan-probe': 'GET 127.0.0.1 /optional',
                               'delete': 'DELETE /delete', 'reject': 'GET 127.0.0.1 /reject',
                               'crash': 'KeyError'}.items():
            with self.subTest(mode=mode):
                self.rejects('unhandled requests: .*' + observed, mode)
        self.qualify('probe', optional_probes={'GET 127.0.0.1 /probe': 'synthetic optional feature'})

    def test_changes_run_for_each_cli(self):
        seen = []

        def check_changes(cli, run, root, args):
            seen.append((cli, run(root / 'generated/fake', cli, 'plan', allow=(0, 2))))
            if cli == 'tofu':
                raise RuntimeError('lost a rule')

        self.rejects('lost a rule', check_changes=check_changes)
        self.assertEqual(seen, [('terraform', 0), ('tofu', 0)])

    def test_opt_outs_need_reasons(self):
        for key, name in {'deny_exempt': '/beta', 'optional_probes': 'GET 127.0.0.1 /probe'}.items():
            for value in ({name: ''}, {name: None}, [name]):
                with self.subTest(key=key, value=value):
                    self.rejects(f'{key} must give a reason', **{key: value})
        self.rejects('undeclared discovery', deny_exempt={'/other': 'not discovery'})


if __name__ == '__main__':
    unittest.main()
