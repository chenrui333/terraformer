# SPDX-License-Identifier: Apache-2.0
"""Start real containers and namespaces, and look for the parent in them.

Every program here is a stand-in: no Terraform, OpenTofu or plugin starts, and
nothing is downloaded. A test removes only what it started itself.
"""
import errno
import hashlib
import http.client
import inspect
import io
import json
import os
from pathlib import Path
import pwd
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import unittest
from unittest import mock
import urllib.error
import urllib.request
import zipfile

import run

sys.path.insert(0, str(run.ROOT / 'tests/providers'))
import fetch
import qualify

PYTHON = os.path.realpath(sys.executable)
RUN = [PYTHON, '-B', str(run.HERE)]
SENTINEL = 'sentinel-of-the-parent'
NAMES = ('DD_API_KEY', 'CLOUDFLARE_API_TOKEN', 'AWS_PROFILE', 'AWS_CONFIG_FILE', 'GOOGLE_APPLICATION_CREDENTIALS', 'CLOUDSDK_CONFIG',
         'KUBECONFIG', 'HTTP_PROXY', 'https_proxy', 'XDG_CONFIG_HOME', 'GIT_ASKPASS', 'TF_CLI_CONFIG_FILE', 'SSH_AUTH_SOCK', 'UNLISTED_NAME')
LINUX = sys.platform == 'linux'
MODES = ([], ['--native']) if LINUX else (['--native'],)
# A socket like the one of an SSH agent, next to the folder of an invocation.
MARK = f'agent-of-{os.getpid()}'
AGENT = Path(os.path.realpath('/tmp'), MARK)
# Prints what a workload can see. 192.0.2.1 is an address for documentation.
DIAL = '''
import socket
def dial(family, address):
    with socket.socket(family) as client:
        client.settimeout(5)
        return client.connect_ex(address)
'''
PROBE = DIAL + '''
import json, os, pathlib, subprocess, sys
def names(folder):
    try:
        return [str(file) for file in pathlib.Path(folder).iterdir()]
    except OSError:
        return []
# The caches of Go stay visible below the home of the account.
files = names(os.environ["HOME"]) + [name for name in names(ACCOUNT) if os.path.basename(name).startswith(".") and not name.endswith("/.cache")]
files += [name for folder in ("/tmp", "/var/tmp", TEMPORARY) for name in names(folder) if MARK in name]
print("SEEN" + json.dumps({"names": sorted(os.environ), "values": [name for name, value in os.environ.items() if SENTINEL in value],
    "uid": os.getuid(), "files": files, "dial": dial(socket.AF_INET, ("192.0.2.1", 80)),
    "child": int(subprocess.check_output([sys.executable, "-c", DIAL + 'print(dial(socket.AF_INET, ("192.0.2.1", 80)))'])),
    "sockets": [path for path in ("/var/run/docker.sock", AGENT) if dial(socket.AF_UNIX, path) == 0]}))
'''.replace('ACCOUNT', repr(pwd.getpwuid(os.getuid()).pw_dir)).replace('SENTINEL', repr(SENTINEL)).replace('MARK', repr(MARK)).replace('TEMPORARY', repr(tempfile.gettempdir())).replace('AGENT', repr(str(AGENT))).replace('DIAL +', f'{DIAL!r} +')


def until(condition, what, seconds=60):
    end = time.monotonic() + seconds
    while not condition():
        if time.monotonic() > end:
            raise AssertionError(f'{what} did not happen')
        time.sleep(0.1)


hosted = unittest.skipUnless(LINUX, 'needs Linux with Docker and sudo; every pull request runs it')


@unittest.skipUnless(LINUX or sys.platform == 'darwin', 'needs Linux or macOS')
class ParentTest(unittest.TestCase):
    """A parent with credentials in its environment and in its home."""
    maxDiff = None

    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.work = Path(folder.name).resolve()
        other = tempfile.NamedTemporaryFile(prefix=MARK)  # of another program
        self.addCleanup(other.close)
        agent = socket.socket(socket.AF_UNIX)
        self.addCleanup(AGENT.unlink)
        self.addCleanup(agent.close)
        agent.bind(str(AGENT))
        agent.listen()
        home = self.work / 'home'
        for name, text in {'.aws/credentials': SENTINEL, '.config/gcloud/application_default_credentials.json': SENTINEL,
                           '.kube/config': SENTINEL, '.gitconfig': SENTINEL, '.netrc': SENTINEL, '.terraformrc': SENTINEL,
                           # The Docker client copies these into the environment of a container.
                           '.docker/config.json': json.dumps({'proxies': {'default': {'httpProxy': f'http://{SENTINEL}.invalid'}}})}.items():
            path = home / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text)
        go = json.loads(subprocess.check_output(['go', 'env', '-json', 'GOCACHE', 'GOMODCACHE', 'GOPATH']))
        self.env = {'PATH': os.environ['PATH'], 'HOME': str(home), 'TMPDIR': str(self.work), 'GOFLAGS': os.environ.get('GOFLAGS', ''),
                    **go, **dict.fromkeys(NAMES, SENTINEL)}

    def containers(self):
        """The containers of this test: they mount its folder."""
        found = []
        for name in subprocess.check_output(['docker', 'ps', '--all', '--quiet'], text=True).split():
            shown = subprocess.run(['docker', 'inspect', name], capture_output=True, text=True)
            if not shown.returncode and any(Path(mount.get('Source', '/')).is_relative_to(self.work) for mount in json.loads(shown.stdout)[0]['Mounts']):
                found.append(name)
        return found

    def script(self, name, text):
        path = self.work / name
        path.write_text(f'#!/usr/bin/env python3\n{text}')
        path.chmod(0o755)
        return path

    def hidden(self, output, added=()):
        """Check what PROBE printed. The script itself added some names."""
        seen = json.loads(re.search('^SEEN(.*)$', output, re.M)[1])
        denied = errno.ENETUNREACH if LINUX else errno.EPERM
        self.assertEqual(
            {**seen, 'names': set(seen['names']) - run.ALLOWED - {'__CF_USER_TEXT_ENCODING', *added}},
            {'names': set(), 'values': [], 'files': [], 'dial': denied, 'child': denied, 'sockets': [], 'uid': os.getuid()})
        self.assertNotIn(SENTINEL, output)

    def launch(self, *args, **options):
        return subprocess.run(args, env=self.env, cwd=run.ROOT, text=True, capture_output=True, timeout=300, **options)


class IsolationTest(ParentTest):
    def test_the_parent_is_not_visible(self):
        for mode in MODES:
            with self.subTest(mode=mode):
                done = self.launch(*RUN, *mode, '--', PYTHON if mode else 'python3', '-c', PROBE)
                self.assertEqual(done.returncode, 0, done.stderr)
                self.hidden(done.stdout)

    def test_exit_status(self):
        for mode in MODES:
            for command, want in (('exit 7', 7), ('kill -SEGV $$', 128 + signal.SIGSEGV)):
                with self.subTest(mode=mode, command=command):
                    self.assertEqual(self.launch(*RUN, *mode, '--', 'sh', '-c', command).returncode, want)

    @hosted
    def test_go_tests(self):
        done = self.launch('bash', 'tests/isolation/go-test.sh', '-count=1', '-v', './tests/isolation')
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        self.assertIn('--- PASS: TestInsideHarness', done.stdout)

    @hosted
    def test_go_tests_in_unusual_folders(self):
        for name in ('a folder', "someone's folder"):
            (self.work / name).symlink_to(run.ROOT)
        with tempfile.TemporaryDirectory(dir=pwd.getpwuid(os.getuid()).pw_dir) as temporary:
            for launcher, variable in (('a folder/tests/isolation/go-test.sh', {}), ("someone's folder/tests/isolation/go-test.sh", {}), (run.HERE.with_name('go-test.sh'), {'GOTMPDIR': temporary})):
                with self.subTest(launcher=launcher):
                    self.env |= variable
                    # Without -count, a test binary writes a log next to itself.
                    done = self.launch('bash', self.work / launcher, '-run=TestInsideHarness', '-v', './tests/isolation')
                    self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
                    self.assertIn('--- PASS: TestInsideHarness', done.stdout)

    @hosted
    def test_a_folder_on_another_disk(self):
        made = subprocess.check_output(['sudo', '-n', 'mktemp', '--directory', '/mnt/isolated-test-XXXXXXXXXX'], text=True)
        folder = Path(made.strip())
        self.addCleanup(subprocess.run, ['sudo', '-n', 'rm', '-r', str(folder)], check=True)
        subprocess.run(['sudo', '-n', 'chown', str(os.getuid()), str(folder)], check=True)
        (folder / 'file').write_text('content')
        for mount in ([], ['--mount', str(folder / 'file')]):
            with self.subTest(mount=mount):
                done = self.launch(*RUN, '--native', *mount, '--', 'cat', str(folder / 'file'))
                self.assertEqual((done.returncode, done.stdout), (0, 'content'), done.stderr)

    def test_go_test_keeps_its_launcher(self):
        (self.work / 'go').write_text('#!/bin/sh\n[ "$1" = env ] && echo "$GOFLAGS" || echo started\n')
        (self.work / 'go').chmod(0o755)
        self.env['PATH'] = f'{self.work}:{self.env["PATH"]}'
        script = str(run.HERE.with_name('go-test.sh'))
        for flags, args, refused in (('', ['-exec', 'env'], True), ('', ['--exec=env'], True), ('', ['-c'], True), ('-p=2 -toolexec=env', [], True),
                                     ('-exec=env', [], True), ('-p=2', ['-count=1', '.', '-args', '-c'], False)):
            with self.subTest(flags=flags, args=args):
                self.env['GOFLAGS'] = flags
                done = self.launch('bash', script, *args)
                self.assertEqual((done.returncode, done.stdout), (64, '') if refused else (0, 'started\n'), done.stderr)

    @hosted
    def test_refuses_an_unsafe_command(self):
        secret = self.work / 'secret'
        secret.write_text(SENTINEL)
        for options, message in ((['--env', 'DD_API_KEY=x'], 'DD_API_KEY'), (['--mount', '/var/run/docker.sock:/x'], 'neither'),
                                 (['--mount', '/etc:/x'], 'settings'), (['--mount', os.path.expanduser('~') + ':/x'], 'settings'),
                                 (['--mount', '/:/x'], 'settings'), (['--mount', f'{secret}:/home/test/.netrc'], 'HOME is not empty')):
            with self.subTest(options=options):
                done = self.launch(*RUN, *options, '--', 'echo', 'started')
                self.assertNotEqual(done.returncode, 0)
                self.assertIn('nothing was started', done.stderr)
                self.assertIn(message, done.stderr)
                self.assertEqual(done.stdout, '')

    @hosted
    def test_the_check_inside(self):
        """Each step has to stop by itself if the one before it did not isolate."""
        step = ['env', '-i', 'LANG=C.UTF-8', f'HOME={self.work}/empty', *RUN, '--exec', '--', 'echo', 'started']
        (self.work / 'empty').mkdir()
        for before, message in ((step, 'network interfaces'), ([*step[:2], 'UNLISTED_NAME=x', *step[2:]], 'UNLISTED_NAME')):
            with self.subTest(message=message):
                done = self.launch(*before)
                self.assertIn(message, done.stderr)
                self.assertEqual((done.returncode, done.stdout), (1, ''))

    @hosted
    def test_no_docker(self):
        with (mock.patch.object(run, 'SOCKET', f'unix://{self.work}/missing.sock'),
              self.assertRaisesRegex(SystemExit, 'nothing was started: no container')):
            run.container(['true'])

    @hosted
    def test_no_namespace(self):
        (self.work / 'go').symlink_to(shutil.which('go'))
        self.env['PATH'] = str(self.work)
        done = self.launch(*RUN, '--native', '--', '/bin/echo', 'started')
        self.assertIn('nothing was started: missing sudo', done.stderr)
        self.assertEqual((done.returncode, done.stdout), (1, ''))

    def workload(self, mode, script):
        """Start a launcher whose workload writes the time into a file, also from a child that ignores signals."""
        beat = self.work / 'beat'
        shutil.rmtree(beat, ignore_errors=True)
        beat.mkdir()
        loop = f"(trap '' TERM HUP INT; while :; do date +%s%N > {beat if mode else '/beat'}/now; sleep 0.1; done) & {script}"
        launcher = subprocess.Popen([*RUN, *mode, '--mount', str(beat) if mode else f'{beat}:/beat:rw', '--', 'sh', '-c', loop],
                                    env=self.env, cwd=run.ROOT)
        self.addCleanup(launcher.wait)
        self.addCleanup(launcher.kill)
        until((beat / 'now').exists, 'the start')
        return launcher, beat / 'now'

    def ended(self, launcher, now):
        """Nothing that this launcher started or made is left."""
        last = now.read_text()
        time.sleep(1.5)
        self.assertEqual(now.read_text(), last, 'the workload still runs')
        self.assertEqual(self.containers() if LINUX else [], [])
        return [path for root in ('/tmp', self.work) for path in Path(root).glob(f'isolated-{launcher.pid}-*')]

    def test_teardown(self):
        for mode in MODES:
            for number in (signal.SIGTERM, signal.SIGINT, signal.SIGKILL):
                with self.subTest(mode=mode, number=number):
                    launcher, now = self.workload(mode, 'wait')
                    launcher.send_signal(number)
                    self.assertNotEqual(launcher.wait(30), 0)
                    if number == signal.SIGKILL:  # nobody waited for the workload, and nobody can remove the folder
                        time.sleep(3)
                        for path in self.ended(launcher, now):
                            shutil.rmtree(path)
                    else:
                        self.assertEqual(self.ended(launcher, now), [])

    def test_a_child_ends_with_its_parent(self):
        for mode in MODES:
            with self.subTest(mode=mode):
                launcher, now = self.workload(mode, 'sleep 1; exit 0')
                self.assertEqual(launcher.wait(30), 0)
                self.assertEqual(self.ended(launcher, now), [])


# Stands in for Terraform. It must never run with a network, whatever it is asked.
TERRAFORM = '''
import contextlib, io, json, sys
if [line.split(":")[0].strip() for line in open("/proc/net/dev").readlines()[2:]] != ["lo"]:
    sys.exit("started with a network: " + " ".join(sys.argv[1:]))
if sys.argv[1] == "providers":
    with contextlib.redirect_stdout(io.StringIO()) as out:
        exec(PROBE)
    print(json.dumps({"provider_schemas": {"registry.terraform.io/SOURCE": {"seen": out.getvalue()}}}))
'''.replace('PROBE', repr(PROBE))


def fake_provider(source, version, mirror):
    """Stands in for the download."""
    folder = Path(mirror, 'registry.terraform.io', source, version)
    (folder / 'linux_amd64').mkdir(parents=True)
    (folder / f'linux_amd64/terraform-provider-{source.split("/")[1]}_v{version}').write_text('')
    return folder


@hosted
class HarnessTest(ParentTest):
    """The scripts of tests/providers, with stand-ins for everything they download or build."""

    def test_schema(self):
        terraform = self.script('terraform', TERRAFORM.replace('SOURCE', 'hashicorp/random'))
        with mock.patch.dict(os.environ, self.env, clear=True), mock.patch.object(fetch, 'provider', fake_provider):
            schema = qualify.exported_schema(terraform, 'hashicorp/random', '1.0.0')
        self.hidden(schema['seen'], ('TF_CLI_CONFIG_FILE', 'TF_IN_AUTOMATION'))

    def test_state(self):
        binary = self.script('cmd.test', f'''
import contextlib, io, json, os
with contextlib.redirect_stdout(io.StringIO()) as out:
    exec({PROBE!r})
open(os.environ["TERRAFORMER_STATE_REPORT"], "w").write(json.dumps({{"connection": out.getvalue(), "types": []}}))
''')
        package = self.work / '1.0.0'
        (package / 'linux_amd64').mkdir(parents=True)
        (package / 'linux_amd64/terraform-provider-vultr_v1.0.0').write_text('')
        collected = {}
        with mock.patch.dict(os.environ, self.env, clear=True):
            qualify.check_state(binary, 'vultr', [], {}, self.work / 'report', collected, package)
        self.assertEqual(collected['1.0.0']['exit'], 0)
        self.hidden(collected['1.0.0']['connection'])

    def functional(self, terraformer):
        """functional.sh with one real case, but no real program."""
        tools = self.work / 'bin'
        tools.mkdir()
        self.script('bin/terraform', TERRAFORM.replace('SOURCE', 'vultr/vultr'))
        # Python imports this first, so functional.sh gets the stand-in for the download too.
        (self.work / 'sitecustomize.py').write_text(
            f'import sys; sys.path.insert(0, {str(run.HERE.parent)!r}); import fetch\n'
            f'from pathlib import Path\n{inspect.getsource(fake_provider)}\nfetch.provider = fake_provider\n')
        self.env['PYTHONPATH'] = str(self.work)
        shutil.copy(tools / 'terraform', tools / 'tofu')
        real, program = shutil.which('go'), '#!/usr/local/bin/python3\n' + terraformer
        self.script('bin/go', f'''
import os, sys
if sys.argv[1] != "build":
    os.execv({real!r}, sys.argv)
target = sys.argv[sys.argv.index("-o") + 1]
open(target, "w").write({program!r})
os.chmod(target, 0o755)
''')
        self.env['PATH'] = f'{tools}:{self.env["PATH"]}'
        self.env['RUNNER_TEMP'] = str(self.work)
        return subprocess.Popen(['bash', 'tests/providers/functional.sh', '=vultr'], env=self.env, cwd=run.ROOT,
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)

    def test_functional(self):
        # The case fails, and then the harness prints the output of the program.
        output, _ = self.functional(PROBE.replace('sorted(os.environ)', '[]').replace('"files": files', '"files": []') + '\nraise SystemExit(3)').communicate(timeout=300)
        self.assertIn('terraformer import exited 3', output)
        self.hidden(output)  # without the variables and files that the case itself adds
        self.assertEqual((self.containers(), list(self.work.glob('functional.*'))), ([], []))

    def test_functional_teardown(self):
        script = self.functional('import time\ntime.sleep(600)')
        try:
            until(lambda: any('/tools/terraformer import' in subprocess.run(['docker', 'top', name], capture_output=True, text=True).stdout
                              for name in self.containers()), 'the start of the program', 120)
            script.terminate()
            output, _ = script.communicate(timeout=60)
            self.assertNotEqual(script.returncode, 0, output)
            self.assertEqual((self.containers(), list(self.work.glob('functional.*'))), ([], []))
        finally:
            script.kill()
            for name in self.containers():
                subprocess.run(['docker', 'rm', '--force', name], stdout=subprocess.DEVNULL)


class FetchTest(unittest.TestCase):
    def test_only_signed_plugins(self):
        with zipfile.ZipFile(archive := io.BytesIO(), 'w') as files:
            files.writestr('terraform-provider-demo_v1.0.0', 'plugin')
        archive, name = archive.getvalue(), 'demo.zip'
        sums = f'{hashlib.sha256(archive).hexdigest()}  {name}\n'.encode()
        package = {'shasums_url': 'sums', 'shasums_signature_url': 'signature', 'download_url': 'archive', 'filename': name,
                   'shasum': hashlib.sha256(archive).hexdigest(), 'signing_keys': {'gpg_public_keys': [{'ascii_armor': 'key'}]}}
        for change, valid, message in (({}, True, None), ({}, False, 'no valid signature'), ({'archive': archive + b'x'}, True, 'wrong checksum'),
                                       ({'sums': sums.replace(b'demo', b'other')}, True, 'wrong checksum')):
            answers = {'sums': sums, 'signature': b'', 'archive': archive, **change}
            with (self.subTest(message=message), tempfile.TemporaryDirectory() as mirror, mock.patch.object(fetch, 'signed', return_value=valid),
                  mock.patch.object(fetch, 'read', side_effect=lambda url: answers.get(url) or json.dumps(package).encode())):
                if message:
                    self.assertRaisesRegex(ValueError, message, fetch.provider, 'Example/demo', '1.0.0', mirror)
                    self.assertEqual(os.listdir(mirror), [])
                else:
                    folder = fetch.provider('Example/demo', '1.0.0', mirror)
                    plugin, = folder.glob('linux_*/terraform-provider-demo_v1.0.0')
                    self.assertTrue(os.access(plugin, os.X_OK))
                    self.assertEqual(folder, Path(mirror, 'registry.terraform.io/example/demo/1.0.0'))

    def test_retries(self):
        missing = urllib.error.HTTPError('https://example.org', 404, 'missing', None, None)
        for answers, want in (([http.client.IncompleteRead(b'da'), b'data'], b'data'), ([ConnectionResetError(), TimeoutError(), b'data'], b'data'),
                              ([http.client.IncompleteRead(b'da')] * 3, http.client.IncompleteRead), ([missing, b'data'], urllib.error.HTTPError)):
            response = mock.MagicMock()
            response.open.return_value.__enter__.return_value.read.side_effect = answers
            with (self.subTest(answers=answers), mock.patch.object(urllib.request, 'build_opener', return_value=response),
                  mock.patch.object(fetch.time, 'sleep')):
                if isinstance(want, bytes):
                    self.assertEqual(fetch.read('https://example.org'), want)
                else:
                    self.assertRaises(want, fetch.read, 'https://example.org')

    @hosted
    def test_signature(self):
        with tempfile.TemporaryDirectory() as home:
            gpg = ['gpg', '--batch', '--homedir', home, '--pinentry-mode', 'loopback', '--passphrase', '']
            keys = []
            for user in ('publisher', 'other'):
                subprocess.run([*gpg, '--quick-gen-key', user, 'ed25519', 'sign'], check=True, capture_output=True)
                keys.append(subprocess.check_output([*gpg, '--armor', '--export', user], text=True))
            signature = subprocess.run([*gpg, '--local-user', 'publisher', '--detach-sign'], input=b'sums', check=True, capture_output=True).stdout
            subprocess.run(['gpgconf', '--homedir', home, '--kill', 'all'], check=True)
        self.assertTrue(fetch.signed(b'sums', signature, keys))
        self.assertFalse(fetch.signed(b'other', signature, keys))
        self.assertFalse(fetch.signed(b'sums', signature, keys[1:]))
        self.assertFalse(fetch.signed(b'sums', signature, []))


# Every file for tests that can start a process, and what it starts.
STARTS = {
    'containers and namespaces': ['tests/isolation/run.py', 'tests/isolation/test_run.py'],
    'gpg, which reads a signature': ['tests/isolation/fetch.py'],
    'programs inside a container': ['tests/providers/functional.py', 'tests/providers/upgrade.py', 'tests/providers/yandex_case.py', 'tests/cli/workflow.py',
                                    'tests/cli/migration_scenarios.py', 'tests/cli/migrations/captures/run.py', 'tests/cli/migrations/lifecycle/run.py',
                                    'tests/kubernetes/import_test.go', 'tests/isolation/isolation.go', 'internal/statecompat/plugin.go'],
    'run.py, git and go build': ['tests/providers/qualify.py', 'tests/providers/parallel.py', 'tests/providers/affected.py',
                                 'tests/providers/inventory_capabilities.py', 'tests/providers/test_affected.py', 'tests/providers/test_matrix.py'],
    'go list, go build and shells': ['build/internal/selection/linked_test.go', 'build/internal/selection/release_tags_test.go',
                                     'build/internal/selection/selection.go', 'cmd/inventory_test.go', 'cmd/internal/review/assess_schema_test.go',
                                     'cmd/internal/review/assess_workflow_test.go', 'internal/hcltoken/token_test.go', 'internal/listcheck/load.go',
                                     'internal/statecompat/check_test.go', 'terraformutils/providerwrapper/provider_test.go',
                                     'terraformutils/terraformoutput/inspect_test.go', 'terraformutils/terraformoutput/unfinished_test.go'],
    'its own test binary': ['cmd/canary_test.go', 'cmd/internal/review/assess_test.go', 'cmd/outcome_test.go', 'terraformutils/terraformoutput/fault_test.go'],
    'version, help, saved plans and review commands': ['.github/scripts/compare-replay.py', '.github/scripts/smoke-review.py'],
    'go, git, gh and scripts of this repository': ['.github/scripts/build-metrics.py', '.github/scripts/release-evidence.py',
                                                   '.github/scripts/test-compare-replay.py', '.github/scripts/test-release-evidence.py'],
}


class PolicyTest(unittest.TestCase):
    def tracked(self, *patterns):
        names = subprocess.run(['git', 'ls-files', '--cached', '--others', '--exclude-standard', '--', *patterns],
                               cwd=run.ROOT, check=True, capture_output=True, text=True).stdout.split()
        return {name: (run.ROOT / name).read_text() for name in names if (run.ROOT / name).is_file()}

    def test_known_starters(self):
        """A new file that starts a process needs a decision: does it start an interpreter, a plugin or a cloud SDK?"""
        starts = re.compile(r'^\s*(import|from) .*\bsubprocess\b|\bos\.(exec|spawn|posix_spawn|system|popen|StartProcess)|"os/exec"', re.M)
        found = {name for name, text in self.tracked('*.py', '*_test.go', 'tests/*.go', 'tools/*.go', 'internal/*.go', 'build/*.go').items() if starts.search(text)}
        self.assertEqual(found, {name for names in STARTS.values() for name in names})

    def test_scripts_use_the_launcher(self):
        starts = re.compile(r'\bdocker\b|\bunshare\b|\bsandbox-exec\b|\bterraform (version|init|validate|plan|apply|providers|show|state)\b'
                            r'|\btofu (version|init|validate|plan|apply|providers|show|state)\b|\bgo run (?!\./build |build/multi-build/main\.go)')
        texts = self.tracked('.github/**', 'build/*.sh', 'tests/*.sh', 'tools/*.sh', '.goreleaser.yaml')
        found = {f'{name}: {line.strip()}' for name, text in texts.items() for line in text.splitlines()
                 if starts.search(line) and not line.lstrip().startswith('#')}
        self.assertEqual(found, set())

    def test_go_tests_use_the_launcher(self):
        """Only Windows runs plain go test. Compiling is fine."""
        found = {f'{name}: {line.strip()}' for name, text in self.tracked('.github/workflows/*', '*.sh', '.github/scripts/*.py').items()
                 for line in text.splitlines() if re.search(r'\bgo test\b|"go", "test"', line) and not re.search(r'^\s*#|go test -c |time_phase|echo', line)}
        self.assertEqual(found, {
            'tests/isolation/go-test.sh: exec go test -exec "$quote$launcher$quote --native --" "$@"',
            ".github/workflows/qualify-providers.yml: run: ${{ runner.os == 'Windows' && 'go test' || 'bash tests/isolation/go-test.sh' }} -count=1 ./terraformutils/terraformoutput",
            '.github/workflows/qualify-providers.yml: run: go test -count=1 "-tags=tfm_select,tfm_github,tfm_local" ./cmd/...'})


if __name__ == '__main__':
    unittest.main()
