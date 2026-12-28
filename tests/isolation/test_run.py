# SPDX-License-Identifier: Apache-2.0
"""Start real containers and namespaces, and look for the parent in them.

Every program here is a stand-in: no Terraform, OpenTofu or plugin starts.
"""
import json
import os
from pathlib import Path
import pwd
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import unittest
from unittest import mock

import run

sys.path.insert(0, str(run.ROOT / 'tests/providers'))
import qualify

RUN = [sys.executable, '-B', str(run.HERE)]
SENTINEL = 'sentinel-of-the-parent'
NAMES = ('DD_API_KEY', 'CLOUDFLARE_API_TOKEN', 'AWS_PROFILE', 'AWS_CONFIG_FILE', 'GOOGLE_APPLICATION_CREDENTIALS', 'CLOUDSDK_CONFIG',
         'KUBECONFIG', 'HTTP_PROXY', 'https_proxy', 'XDG_CONFIG_HOME', 'GIT_ASKPASS', 'TF_CLI_CONFIG_FILE', 'SSH_AUTH_SOCK', 'UNLISTED_NAME')
# Prints what a workload can see. It connects nowhere: UDP sends nothing here.
PROBE = '''
import json, os, pathlib, socket
def route(address):
    try:
        socket.socket(socket.AF_INET, socket.SOCK_DGRAM).connect((address, 9))
    except OSError:
        return False
    return True
# The caches of Go stay visible below the home of the account.
files = [*pathlib.Path(os.environ["HOME"]).iterdir(), *(file for file in pathlib.Path(ACCOUNT).glob(".*") if file.name != ".cache")]
print("SEEN" + json.dumps({"names": sorted(os.environ), "values": list(os.environ.values()), "uid": os.getuid(),
    "files": [str(file) for file in files],
    "interfaces": [line.split(":")[0].strip() for line in open("/proc/net/dev").readlines()[2:]],
    "route": route("198.51.100.1"), "docker": os.path.exists("/var/run/docker.sock")}))
'''.replace('ACCOUNT', repr(pwd.getpwuid(os.getuid()).pw_dir))


def containers():
    return subprocess.run(['docker', 'ps', '--all', '--quiet', '--filter', f'ancestor={run.IMAGE}'],
                          check=True, capture_output=True, text=True).stdout.split()


def until(condition, what, seconds=60):
    end = time.monotonic() + seconds
    while not condition():
        if time.monotonic() > end:
            raise AssertionError(f'{what} did not happen')
        time.sleep(0.1)


@unittest.skipUnless(sys.platform == 'linux', 'needs Linux with Docker and sudo; it runs in every pull request')
class ParentTest(unittest.TestCase):
    """A parent with credentials in its environment and in its home."""

    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.work = Path(folder.name)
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

    def script(self, name, text):
        path = self.work / name
        path.write_text(f'#!/usr/bin/env python3\n{text}')
        path.chmod(0o755)
        return path

    def hidden(self, output):
        """Check what PROBE printed."""
        seen = json.loads(re.search('^SEEN(.*)$', output, re.M)[1])
        self.assertEqual(set(seen['names']) - run.ALLOWED, set())
        self.assertFalse([value for value in seen['values'] if SENTINEL in value])
        self.assertEqual((seen['files'], seen['interfaces'], seen['route'], seen['docker']), ([], ['lo'], False, False))
        self.assertEqual(seen['uid'], os.getuid())
        self.assertNotIn(SENTINEL, output)

    def launch(self, *args, **options):
        return subprocess.run(args, env=self.env, cwd=run.ROOT, text=True, capture_output=True, timeout=300, **options)


class IsolationTest(ParentTest):
    def test_the_parent_is_not_visible(self):
        for mode in ([], ['--native']):
            with self.subTest(mode=mode):
                done = self.launch(*RUN, *mode, '--', 'python3', '-c', PROBE)
                self.assertEqual(done.returncode, 0, done.stderr)
                self.hidden(done.stdout)

    def test_exit_status(self):
        for mode in ([], ['--native']):
            for command, want in (('exit 7', 7), ('kill -SEGV $$', 128 + signal.SIGSEGV)):
                with self.subTest(mode=mode, command=command):
                    self.assertEqual(self.launch(*RUN, *mode, '--', 'sh', '-c', command).returncode, want)

    def test_go_tests(self):
        done = self.launch('bash', 'tests/isolation/go-test.sh', '-count=1', '-v', './tests/isolation')
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        self.assertIn('--- PASS: TestInsideHarness', done.stdout)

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

    def test_the_check_inside(self):
        """Each step has to stop by itself if the one before it did not isolate."""
        step = ['env', '-i', 'LANG=C.UTF-8', f'HOME={self.work}/empty', *RUN, '--exec', '--', 'echo', 'started']
        (self.work / 'empty').mkdir()
        for before, message in ((step, 'network interfaces'), ([*step[:2], 'UNLISTED_NAME=x', *step[2:]], 'UNLISTED_NAME')):
            with self.subTest(message=message):
                done = self.launch(*before)
                self.assertIn(message, done.stderr)
                self.assertEqual((done.returncode, done.stdout), (1, ''))

    def test_no_docker(self):
        with (mock.patch.object(run, 'SOCKET', f'unix://{self.work}/missing.sock'),
              self.assertRaisesRegex(SystemExit, 'nothing was started: no container')):
            run.container(['true'])

    def test_no_namespace(self):
        (self.work / 'go').symlink_to(shutil.which('go'))
        self.env['PATH'] = str(self.work)
        done = self.launch(*RUN, '--native', '--', '/bin/echo', 'started')
        self.assertIn('nothing was started: Go tests need Linux with sudo', done.stderr)
        self.assertEqual((done.returncode, done.stdout), (1, ''))

    def beats(self, *mode, number=signal.SIGTERM):
        """Kill a launcher and see that its workload stops too."""
        beat = self.work / 'beat'
        beat.mkdir(exist_ok=True)
        target = '/beat' if not mode else str(beat)
        mount = [f'{beat}:/beat:rw'] if not mode else [str(beat)]
        # The grandchild ignores signals and would survive its parent.
        loop = f"trap '' TERM HUP INT; while :; do date +%s%N > {target}/now; sleep 0.1; done"
        launcher = subprocess.Popen([*RUN, *mode, '--mount', *mount, '--', 'sh', '-c', f'({loop}) & wait'], env=self.env, cwd=run.ROOT)
        try:
            until((beat / 'now').exists, 'the start')
            launcher.send_signal(number)
            self.assertNotEqual(launcher.wait(30), 0)
            if number == signal.SIGKILL:  # nobody waited for the workload
                time.sleep(3)
            last = (beat / 'now').read_text()
            time.sleep(1)
            self.assertEqual((beat / 'now').read_text(), last, 'the workload still runs')
        finally:
            launcher.kill()
            launcher.wait()

    def test_teardown(self):
        for mode in ((), ('--native',)):
            for number in (signal.SIGTERM, signal.SIGINT, signal.SIGKILL):
                with self.subTest(mode=mode, number=number):
                    before = set(Path('/tmp').glob('isolated-*')) | set(self.work.glob('isolated-*'))
                    self.beats(*mode, number=number)
                    self.assertEqual(containers(), [])
                    if number != signal.SIGKILL:  # nothing can clean up after that
                        self.assertEqual((set(Path('/tmp').glob('isolated-*')) | set(self.work.glob('isolated-*'))) - before, set())
                shutil.rmtree(self.work / 'beat', ignore_errors=True)


# Terraform for qualify.py: it "installs" a plugin and answers with what it sees.
TERRAFORM = '''
import pathlib, sys
if sys.argv[1] == "init":
    folder = pathlib.Path(".terraform/providers/registry.terraform.io/hashicorp/random/1.0.0/linux_amd64")
    folder.mkdir(parents=True)
    (folder / "terraform-provider-random_v1.0.0").write_text("")
elif sys.argv[1] == "providers":
    import contextlib, io, json
    with contextlib.redirect_stdout(io.StringIO()) as out:
        exec(PROBE)
    print(json.dumps({"provider_schemas": {"registry.terraform.io/hashicorp/random": {"seen": out.getvalue()}}}))
'''.replace('PROBE', repr(PROBE))


class HarnessTest(ParentTest):
    """The scripts of tests/providers, with stand-ins for everything they download or build."""

    def test_schema(self):
        terraform = self.script('terraform', TERRAFORM)
        with mock.patch.dict(os.environ, self.env, clear=True):
            schema = qualify.exported_schema(terraform, 'hashicorp/random', '1.0.0')
        self.hidden(schema['seen'])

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
        self.script('bin/terraform', TERRAFORM.replace('hashicorp/random', 'vultr/vultr').replace('-random_v', '-vultr_v')
                    .replace('1.0.0', json.loads(qualify.PINS.read_text())['vultr']['version']))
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
        output, _ = self.functional(PROBE.replace('sorted(os.environ)', '[]').replace('str(file) for file in files', '') + '\nraise SystemExit(3)').communicate(timeout=300)
        self.assertIn('terraformer import exited 3', output)
        self.hidden(output)  # without the variables and files that the case itself adds
        self.assertEqual((containers(), list(self.work.glob('functional.*'))), ([], []))

    def test_functional_teardown(self):
        script = self.functional('import time\ntime.sleep(600)')
        try:
            until(lambda: 'functional.py' in subprocess.check_output(['docker', 'ps', '--no-trunc', '--format', '{{.Command}}'], text=True),
                  'the start of the case', 120)
            script.terminate()
            output, _ = script.communicate(timeout=60)
            self.assertNotEqual(script.returncode, 0, output)
            self.assertEqual((containers(), list(self.work.glob('functional.*'))), ([], []))
        finally:
            script.kill()


class PolicyTest(unittest.TestCase):
    def test_one_launcher(self):
        """Tests and scripts start containers and interpreters only through this folder."""
        starts = re.compile(r"""\bdocker (run|create|exec)\b|['"]docker['"], |\bunshare\b|Command(Context)?\([^)]*"(terraform|tofu|docker)"|"""
                            r"""LookPath\("(terraform|tofu|docker)"\)|statecompat\.Start\(|-chdir=|\bterraform (init|plan|apply)\b.*&&""")
        files = subprocess.run(['git', 'ls-files', '--cached', '--others', '--exclude-standard', '--', 'tests', 'tools', 'cmd', 'internal', 'terraformutils', 'build', '.github', 'providers/**/*_test.go'],
                               cwd=run.ROOT, check=True, capture_output=True, text=True).stdout.split()
        found = {name for name in files if Path(name).suffix in ('.go', '.py', '.sh', '.yml', '.yaml') and (run.ROOT / name).is_file()
                 and starts.search((run.ROOT / name).read_text())}
        self.assertEqual(found, {
            'tests/isolation/run.py', 'tests/isolation/test_run.py',
            'cmd/state_compat_test.go',  # statecompat.Start checks the isolation
            'tests/kubernetes/import_test.go',  # links in its own folder, after the same check
        })


if __name__ == '__main__':
    unittest.main()
