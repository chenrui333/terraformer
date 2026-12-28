#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Run a test command without the network, environment and home of this machine.

run.py [--mount HOST:INSIDE[:rw]]... [--env NAME=VALUE]... [--host NAME]... -- COMMAND...
    In a container. Everything that starts Terraform, OpenTofu or a plugin needs this.
run.py --native [--mount PATH]... -- COMMAND...
    With the tools of this Linux machine, for Go tests. See go-test.sh.

The command gets only the variables in variables.txt, an empty home and the
loopback interface. It ends when this launcher ends, for whatever reason.
Nothing switches this off: without isolation, the command does not start.
"""
import argparse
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
    if unknown := sorted(os.environ.keys() - ALLOWED):
        stop(f'unexpected environment variables {unknown}')
    try:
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
        except OSError:
            continue
        stop(f'a route to {address}')


def supervise(command):
    """Run the command until it ends or the launcher does, which closes our input.

    The namespace or container ends with this process, and with it every child."""
    child = subprocess.Popen(command, stdin=subprocess.DEVNULL)

    def watch():
        while os.read(0, 1):
            pass
        os._exit(128 + signal.SIGTERM)

    threading.Thread(target=watch, daemon=True).start()
    status = child.wait()
    return 128 - status if status < 0 else status


def enter(plan):
    """As root in new namespaces: start loopback and hide the home and the sockets of the host."""
    def mount(*args):
        subprocess.run(['mount', *args], check=True)

    subprocess.run(['ip', 'link', 'set', 'lo', 'up'], check=True)
    mount('-t', 'tmpfs', 'tmpfs', '/run')  # for example the socket of Docker
    kept = Path('/run/kept')
    kept.mkdir()
    paths = [Path(path) for path in plan['keep']]
    for index, path in enumerate(paths):
        copy = kept / str(index)
        copy.mkdir() if path.is_dir() else copy.touch()
        mount('--bind', str(path), str(copy))
    mount('-t', 'tmpfs', '-o', 'mode=755', 'tmpfs', plan['home'])
    for index, path in enumerate(paths):
        copy = kept / str(index)
        if not path.exists():
            (path if copy.is_dir() else path.parent).mkdir(parents=True, exist_ok=True)
            if not copy.is_dir():
                path.touch()
        mount('--bind', str(copy), str(path))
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
    for spec in [f'{HERE.parent}:/isolation', *mounts]:
        options += ['--mount', bind(spec)]
    name = f'{LABEL}-{uuid.uuid4().hex}'
    # The settings of the Docker client can add proxies to the environment.
    with tempfile.TemporaryDirectory(prefix='isolated-') as empty:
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
                    '/usr/local/bin/python3', '-I', '-B', '/isolation/run.py', '--inside', '--', *command, timeout=120)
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


def native(command, mounts=()):
    """Run a command with the tools of this machine in new namespaces. Return its exit status."""
    if missing := [tool for tool in ('sudo', 'unshare', 'setpriv', 'ip', 'mount', 'go') if not shutil.which(tool)]:
        stop(f'Go tests need Linux with {", ".join(missing)}. Run them on GitHub')
    go = json.loads(subprocess.check_output(['go', 'env', '-json', 'GOROOT', 'GOCACHE', 'GOMODCACHE', 'GOPATH'], stdin=subprocess.DEVNULL))
    if subprocess.run(['sudo', '-n', 'true'], stdin=subprocess.DEVNULL).returncode:
        stop('no network namespace without sudo')
    for path in mounts:
        bind(f'{path}:{path}')
    home = Path(pwd.getpwuid(os.getuid()).pw_dir).resolve()
    keep = {str(ROOT), str(Path.cwd()), go['GOROOT'], go['GOCACHE'], go['GOMODCACHE'], *(str(Path(path).resolve()) for path in mounts)}
    # A parent folder already contains the others.
    keep = sorted(path for path in keep if Path(path).exists() and not any(str(parent) in keep for parent in Path(path).parents))
    if any(home.is_relative_to(path) for path in keep):
        stop(f'a mount contains {home}')
    with tempfile.TemporaryDirectory(prefix='isolated-', dir='/tmp') as work:
        for name in ('home', 'tmp'):
            Path(work, name).mkdir()
        env = {name: value for name, value in os.environ.items() if name in ALLOWED} | FIXED | {
            'HOME': f'{work}/home', 'TMPDIR': f'{work}/tmp', 'PATH': f"{go['GOROOT']}/bin:{SYSTEM}", 'CI': 'true',
            'GOCACHE': go['GOCACHE'], 'GOMODCACHE': go['GOMODCACHE'], 'GOPATH': go['GOPATH'], 'GOPROXY': 'off', 'GOTOOLCHAIN': 'local'}
        plan = {'home': str(home), 'keep': [path for path in keep if Path(path).is_relative_to(home)], 'directory': os.getcwd(), 'command': [
            'setpriv', '--reuid', str(os.getuid()), '--regid', str(os.getgid()), '--clear-groups', '--no-new-privs', '--bounding-set=-all',
            '--inh-caps=-all', '--', 'env', '-i', *(f'{key}={value}' for key, value in env.items()),
            '/usr/bin/python3', '-I', '-B', str(HERE), '--exec', '--', *command]}
        process = subprocess.Popen(
            ['sudo', '-n', 'env', '-i', f'PATH={SYSTEM}', 'unshare', '--net', '--mount', '--pid', '--fork', '--kill-child', '--mount-proc', '--',
             '/usr/bin/python3', '-I', '-B', str(HERE), '--enter', '--', json.dumps(plan)], stdin=subprocess.PIPE)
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
