#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Run a test command without the network, environment and home of this machine.

run.py [--mount HOST:INSIDE[:rw]]... [--env NAME=VALUE]... [--host NAME]... -- COMMAND...
    In a container. Everything that starts Terraform, OpenTofu or a plugin needs this.
run.py --native [--mount PATH]... -- COMMAND...
    With the tools of this machine, for Go tests: in new namespaces on Linux and in
    a sandbox on macOS. See go-test.sh.

The command gets only the variables in variables.txt, an empty home and the
loopback interface. It ends when this launcher ends, for whatever reason.
Nothing switches this off: without isolation, the command does not start.
"""
import argparse
import contextlib
import errno
import json
import os
from pathlib import Path
import pwd
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import uuid

HERE = Path(__file__).resolve()
ROOT = HERE.parents[2]
IMAGE = 'python:3.13-slim-bookworm@sha256:f0fa218d5b06f9b9235024fa061cde2cb141f726de52134471053d2d9b5324a3'
LABEL = 'terraformer-isolated'
ALLOWED = frozenset(HERE.with_name('variables.txt').read_text().split())
FIXED = {'LANG': 'C.UTF-8', 'CHECKPOINT_DISABLE': '1'}
SYSTEM = '/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin'
SOCKET = 'unix:///var/run/docker.sock'
# The last matching rule wins. "allow network* (local ip ...)" would also allow
# connections to other machines, because they start at a local address. Sockets
# with a path can belong to the SSH agent or to Docker, and securityd has the
# keychain. crypto/x509 still needs trustd.
SANDBOX = """(version 1)
(allow default)
(deny network*)
(allow network-bind network-inbound (local ip "localhost:*"))
(allow network-outbound (remote ip "localhost:*"))
(allow network-bind network-inbound (local unix-socket (subpath {work})))
(allow network-outbound (remote unix-socket (subpath {work})))
(deny mach-lookup (global-name "com.apple.SecurityServer") (global-name "com.apple.securityd.xpc") (global-name "com.apple.secd"))
(deny file-read* file-write* {hidden})
(allow file-read* file-write* {kept})
(allow file-read-metadata {parents})
"""
# Folders of users: homes, temporary files with sockets, keychains and other disks.
HIDDEN = {'linux': ('/run', '/tmp', '/var/tmp'),
          'darwin': ('/Users', '/private/tmp', '/private/var/tmp', '/private/var/folders', '/Library/Keychains', '/Volumes')}
SIGNALS = (signal.SIGHUP, signal.SIGINT, signal.SIGQUIT, signal.SIGTERM)


def stop(reason):
    raise SystemExit(f'Not isolated, so nothing was started: {reason}')


def exit_on_signals():
    """Leave through the finally blocks, which remove containers and folders."""
    def leave(number, frame):
        for other in SIGNALS:
            signal.signal(other, signal.SIG_IGN)
        raise SystemExit(128 + number)
    for number in SIGNALS:
        signal.signal(number, leave)


# --- Inside -----------------------------------------------------------------

def check():
    """Stop if this process could reach a network or knows anything about the host."""
    # macOS adds this one to every process that uses its frameworks.
    if unknown := sorted(os.environ.keys() - ALLOWED - {'__CF_USER_TEXT_ENCODING'}):
        stop(f'unexpected environment variables {unknown}')
    try:
        if sys.platform == 'darwin':  # It cannot hide the interfaces, but it denies each use.
            interfaces = {'lo'}
        else:
            interfaces = {line.split(':')[0].strip() for line in Path('/proc/net/dev').read_text().splitlines()[2:]}
        files = os.listdir(os.environ['HOME'])
    except (OSError, KeyError) as error:
        stop(f'cannot check it: {error!r}')
    if interfaces != {'lo'}:
        stop(f'network interfaces {sorted(interfaces)}')
    if files:
        stop('HOME is not empty')
    # To connect UDP only looks up a route. It sends nothing.
    for family, address in ((socket.AF_INET, '198.51.100.1'), (socket.AF_INET6, '2001:db8::1')):
        try:
            with socket.socket(family, socket.SOCK_DGRAM) as probe:
                probe.connect((address, 9))
        except OSError as error:
            if sys.platform != 'darwin' or error.errno == errno.EPERM:
                continue
        stop(f'a route to {address}')


def supervise(command):
    """Run the command until it ends or the launcher does, which closes our input.

    The namespace or container ends with this process, and with it every child.
    macOS has neither, so end the process group there."""
    child = subprocess.Popen(command, stdin=subprocess.DEVNULL, start_new_session=True)

    def watch():
        while os.read(0, 1):
            pass
        os.killpg(child.pid, signal.SIGKILL)
        os._exit(128 + signal.SIGTERM)

    threading.Thread(target=watch, daemon=True).start()
    status = child.wait()
    with contextlib.suppress(ProcessLookupError, PermissionError):  # macOS reports the second for a group of zombies
        os.killpg(child.pid, signal.SIGKILL)
    return 128 - status if status < 0 else status


def enter(plan):
    """As root in new namespaces: start loopback and hide the folders of users, with their sockets."""
    def mount(*args, **options):
        subprocess.run(['mount', *args], check=True, **options)

    subprocess.run(['ip', 'link', 'set', 'lo', 'up'], check=True)
    # An open file still leads to a folder that a mount hides later.
    kept = [(Path(path), os.open(path, os.O_PATH), os.path.isdir(path)) for path in plan['keep']]
    for folder in plan['hidden']:
        mount('-t', 'tmpfs', '-o', f"mode={'1777' if folder.endswith('tmp') else '755'}", 'tmpfs', folder)
    for path, file, folder in kept:
        (path if folder else path.parent).mkdir(parents=True, exist_ok=True)
        if not folder:
            path.touch()
        mount('--no-canonicalize', '--bind', f'/proc/self/fd/{file}', str(path), pass_fds=[file])
        os.close(file)
    os.chdir(plan['directory'])
    return supervise(plan['command'])


# --- Launcher ---------------------------------------------------------------

def bind(spec):
    """Mount one folder or file, but nothing that holds the settings of a user or of the host."""
    source, target, *mode = spec.split(':')
    path = Path(source).resolve()
    if not path.is_absolute() or not (path.is_dir() or path.is_file()):
        stop(f'{source} is neither a folder nor a file')
    home = Path(pwd.getpwuid(os.getuid()).pw_dir).resolve()
    below = path.relative_to(home).parts if path.is_relative_to(home) else ()
    if home.is_relative_to(path) or below and below[0].startswith('.') or path.parts[1] in ('etc', 'run', 'proc', 'sys', 'dev'):
        stop(f'{source} can hold settings of the host')
    if mode not in ([], ['rw']):
        stop(f'unknown mount mode in {spec}')
    return f'type=bind,source={path},target={target}' + ('' if mode else ',readonly')


def container(command, mounts=(), env=None, hosts=(), stdout=None, stderr=None):
    """Run a command in a new container. Return its CompletedProcess."""
    env = {'HOME': '/home/test', 'TMPDIR': '/tmp', 'PATH': SYSTEM, **FIXED, **(env or {})}
    if unknown := sorted(env.keys() - ALLOWED):
        stop(f'unexpected environment variables {unknown}; see {HERE.with_name("variables.txt")}')
    options = [f'--add-host={host}:127.0.0.1' for host in hosts]
    for spec in [f'{HERE.parent}:/src/tests/isolation', *mounts]:
        options += ['--mount', bind(spec)]
    name = f'{LABEL}-{uuid.uuid4().hex}'
    # The settings of the Docker client can add proxies to the environment.
    with tempfile.TemporaryDirectory(prefix=f'isolated-{os.getpid()}-') as empty:
        client = {'PATH': '/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin', 'HOME': empty, 'DOCKER_CONFIG': empty}
        docker = ['docker', '--host', SOCKET]

        def call(*args, **more):
            return subprocess.run([*docker, *args], env=client, stdin=subprocess.DEVNULL,
                                  stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, **more)

        process = None
        try:
            if call('image', 'inspect', IMAGE).returncode and (pulled := call('pull', '--quiet', IMAGE)).returncode:
                stop(f'no container: {pulled.stderr.strip()}')
            # A signal in between could leave a container that nobody knows.
            previous = signal.pthread_sigmask(signal.SIG_BLOCK, SIGNALS)
            try:
                created = call(
                    'create', '--name', name, '--label', LABEL, '--rm', '--init', '--interactive', '--pull=never', '--network=none',
                    '--cap-drop=ALL', '--security-opt=no-new-privileges', '--read-only', '--user', f'{os.getuid()}:{os.getgid()}',
                    '--workdir', '/tmp', '--tmpfs', '/tmp:rw,exec,nosuid,size=512m', '--tmpfs', '/home/test:rw,nosuid,size=64m,mode=1777',
                    *options, IMAGE, 'env', '-i', *(f'{key}={value}' for key, value in env.items()),
                    '/usr/local/bin/python3', '-I', '-B', '/src/tests/isolation/run.py', '--inside', '--', *command, timeout=120)
            finally:
                signal.pthread_sigmask(signal.SIG_SETMASK, previous)
            if created.returncode:
                stop(f'no container: {created.stderr.strip()}')
            process = subprocess.Popen([*docker, 'start', '--attach', '--interactive', name], env=client,
                                       stdin=subprocess.PIPE, stdout=stdout, stderr=stderr)
            output = process.stdout.read() if process.stdout else None
            return subprocess.CompletedProcess(command, process.wait(), output)
        except FileNotFoundError:
            stop('no container: Docker is not installed')
        finally:
            if shutil.which('docker', path=client['PATH']):
                call('rm', '--force', name)  # usually gone already
            if process:
                process.stdin.close()
                process.wait()
                if process.stdout:
                    process.stdout.close()


def native(command, mounts=()):
    """Run a command with the tools of this machine. Return its exit status."""
    tools = {'linux': ('sudo', 'unshare', 'setpriv', 'ip', 'mount', 'go'), 'darwin': ('sandbox-exec', 'go')}.get(sys.platform)
    if not tools:
        stop(f'this needs Linux or macOS, not {sys.platform}')
    if missing := [tool for tool in tools if not shutil.which(tool)]:
        stop(f'missing {", ".join(missing)}')
    if sys.platform == 'linux' and subprocess.run(['sudo', '-n', 'true'], stdin=subprocess.DEVNULL).returncode:
        stop('a network namespace needs sudo; run "sudo -v" first')
    for path in mounts:
        bind(f'{path}:{path}')
    go = json.loads(subprocess.check_output(['go', 'env', '-json', 'GOROOT', 'GOCACHE', 'GOMODCACHE', 'GOPATH'], stdin=subprocess.DEVNULL))
    home = Path(pwd.getpwuid(os.getuid()).pw_dir).resolve()
    keep = {Path(path).resolve() for path in (ROOT, Path.cwd(), go['GOROOT'], go['GOCACHE'], go['GOMODCACHE'], sys.base_prefix, *mounts)}
    if (binary := Path(command[0]).absolute()).is_file():
        # Next to a test binary, go test wants files such as its log.
        keep.add((binary.parent if binary.parent.parent.name.startswith('go-build') else binary).resolve())
    if any(home.is_relative_to(path) for path in keep):
        stop(f'a mount contains {home}')
    hidden, programs = [str(home), *HIDDEN[sys.platform]], [f"{go['GOROOT']}/bin"]
    if sys.platform == 'darwin':
        # git and python3 in /usr/bin only look for these, and want a cache in a hidden folder.
        found = subprocess.run(['xcode-select', '--print-path'], stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, text=True)
        programs += ['/opt/homebrew/bin'] + ([f'{found.stdout.strip()}/usr/bin'] if found.returncode == 0 else [])
    # Short, because the path of a socket has a limit. Others see only that it exists.
    with tempfile.TemporaryDirectory(prefix=f'isolated-{os.getpid()}-', dir=os.path.realpath('/tmp')) as work:
        for name in ('home', 'tmp'):
            Path(work, name).mkdir()
        keep.add(Path(work))
        # A parent folder already contains the others.
        keep = sorted(str(path) for path in keep if path.exists() and not keep.intersection(path.parents))
        env = {name: value for name, value in os.environ.items() if name in ALLOWED} | FIXED | {
            'HOME': f'{work}/home', 'TMPDIR': f'{work}/tmp', 'PATH': ':'.join([*programs, SYSTEM]),
            'GOCACHE': go['GOCACHE'], 'GOMODCACHE': go['GOMODCACHE'], 'GOPATH': go['GOPATH'], 'GOPROXY': 'off', 'GOTOOLCHAIN': 'local'}
        python = os.path.realpath(sys.executable)
        inside = ['env', '-i', *(f'{key}={value}' for key, value in env.items()), python, '-I', '-B', str(HERE)]
        if sys.platform == 'darwin':
            def rules(kind, paths):
                return ' '.join(f'({kind} {json.dumps(str(path))})' for path in paths)

            parents = {parent for path in keep for parent in Path(path).parents}
            profile = SANDBOX.format(work=json.dumps(work), hidden=rules('subpath', hidden), kept=rules('subpath', keep),
                                     parents=rules('literal', sorted(parents)))
            launch = ['sandbox-exec', '-p', profile, *inside, '--inside', '--', *command]
        else:
            plan = {'hidden': hidden, 'directory': os.getcwd(),
                    'keep': [path for path in keep if any(Path(path).is_relative_to(folder) for folder in hidden)], 'command': [
                        'setpriv', '--reuid', str(os.getuid()), '--regid', str(os.getgid()), '--clear-groups', '--no-new-privs',
                        '--bounding-set=-all', '--inh-caps=-all', '--', *inside, '--exec', '--', *command]}
            launch = ['sudo', '-n', 'env', '-i', f'PATH={SYSTEM}', 'unshare', '--net', '--mount', '--pid', '--fork', '--kill-child',
                      '--mount-proc', '--', python, '-I', '-B', str(HERE), '--enter', '--', json.dumps(plan)]
        process = subprocess.Popen(launch, stdin=subprocess.PIPE)
        try:
            return process.wait()
        finally:
            process.stdin.close()
            process.wait()


def main():
    split = sys.argv.index('--') if '--' in sys.argv else len(sys.argv)
    options, command = sys.argv[1:split], sys.argv[split + 1:]
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--native', action='store_true')
    parser.add_argument('--mount', action='append', default=[])
    parser.add_argument('--env', action='append', default=[])
    parser.add_argument('--host', action='append', default=[])
    for step in ('--inside', '--enter', '--exec'):  # the launcher uses these
        parser.add_argument(step, action='store_true', help=argparse.SUPPRESS)
    args = parser.parse_args(options)
    if not command:
        parser.error('put the command after --')
    if args.enter:
        return enter(json.loads(command[0]))
    if args.inside or args.exec:
        check()
        if args.inside:
            return supervise(command)
        os.execvp(command[0], command)
    exit_on_signals()
    if args.native:
        if args.env or args.host:
            parser.error('--native takes the listed variables from the environment')
        return native(command, args.mount)
    return container(command, args.mount, dict(item.split('=', 1) for item in args.env), args.host).returncode


if __name__ == '__main__':
    sys.exit(main())
