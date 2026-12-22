# SPDX-License-Identifier: Apache-2.0
"""Exercise both Yandex SDKs against a loopback-only gRPC service catalog."""
from contextlib import contextmanager
import subprocess
import threading
from types import SimpleNamespace


TOKEN = 't1.fixture.not-a-real-iam-token'


@contextmanager
def serve(tools, denied):
    server = SimpleNamespace(requests=[], unhandled=[], deny=False)
    with subprocess.Popen([tools / 'yandex-api'], cwd=tools, env={'YC_TOKEN': TOKEN},
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as api:
        if api.stdout.readline() != 'ready\n':
            raise RuntimeError('Yandex gRPC fixture did not start')

        # Acknowledge each RPC before it can finish, so the request log is
        # complete when the harness switches between import and plan phases.
        def record():
            for line in api.stdout:
                operation = line.rstrip('\n')
                if operation.startswith('unhandled:'):
                    server.unhandled.append(operation.removeprefix('unhandled:'))
                    print('recorded', file=api.stdin, flush=True)
                    continue
                repeated = operation.startswith('list:') and operation in server.requests
                server.requests.append(operation)
                if repeated:
                    server.unhandled.append('repeated page ' + operation)
                    reply = 'repeated page'
                elif server.deny == operation or (server.deny is True and operation.startswith('list:')):
                    reply = denied
                else:
                    reply = 'ok'
                print(reply, file=api.stdin, flush=True)

        thread = threading.Thread(target=record)
        thread.start()
        try:
            yield server
        finally:
            api.terminate()
            thread.join()


def case(key):
    services = {'network': 'vpc_network', 'subnet': 'vpc_subnet', 'disk': 'compute_disk', 'instance': 'compute_instance'}
    expected = {'yandex_' + kind: [f'{name}-1', f'{name}-2'] for name, kind in services.items()}
    return {
        'args': [key, '--resources=' + ','.join(services), '--folder_ids=fixture-folder'],
        'env': {'YC_TOKEN': TOKEN},
        'sensitive': [TOKEN],
        'hosts': ['api.cloud.yandex.net', 'services.fixture.test'],
        'serve': serve,
        'expected': expected,
        'discovery': [f'list:{name}:{page}' for name in services for page in ('first', 'next')],
        'reads': [f'get:{item}' for ids in expected.values() for item in ids]
                 + ['subnets:network-1', 'subnets:network-2'],
    }
