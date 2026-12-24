# SPDX-License-Identifier: Apache-2.0
"""Run only through workflow.sh inside its network-isolated container."""

import json
import ssl
import subprocess
import sys
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from urllib.parse import parse_qs


FIXTURES = Path(__file__).resolve().parent / 'fixtures'
BINARY = Path(sys.argv[1]).resolve()
PROFILE = sys.argv[2]
EAST = FIXTURES / 'east.json'
OTHER = FIXTURES / 'west-account.json'
MAPPING = FIXTURES / 'mapping.json'
NETWORK = FIXTURES / 'network.json'
LEGACY = FIXTURES / 'legacy.json'


class AmazonQuery(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        query = parse_qs(self.rfile.read(int(self.headers['Content-Length'])).decode())
        action = query['Action'][0]
        self.server.actions.append(action)
        service = 'sts' if action == 'GetCallerIdentity' else 'ec2'
        if self.headers['Host'] != f'{service}.us-east-1.amazonaws.com':
            self.send_error(400)
            return
        status = 200
        if action == 'GetCallerIdentity':
            xml = ('<GetCallerIdentityResponse><GetCallerIdentityResult>'
                   '<Account>111111111111</Account>'
                   '<Arn>arn:aws:iam::111111111111:user/audit</Arn><UserId>audit</UserId>'
                   '</GetCallerIdentityResult></GetCallerIdentityResponse>')
        elif action == 'DescribeVpcs' and self.server.denied:
            status = 403
            xml = ('<Response><Errors><Error><Code>UnauthorizedOperation</Code>'
                   '<Message>private-error-marker</Message></Error></Errors></Response>')
        elif action == 'DescribeVpcs':
            page = 2 if query.get('NextToken') == ['page-two'] else 1
            token = '<nextToken>page-two</nextToken>' if page == 1 else ''
            xml = ('<DescribeVpcsResponse><vpcSet><item>'
                   f'<vpcId>vpc-1111111111111111{page}</vpcId><state>available</state>'
                   f'<cidrBlock>10.1{page}.0.0/16</cidrBlock><ownerId>111111111111</ownerId>'
                   '<instanceTenancy>default</instanceTenancy><isDefault>false</isDefault>'
                   f'</item></vpcSet>{token}</DescribeVpcsResponse>')
        else:
            self.send_error(400)
            return
        self.send_response(status)
        self.send_header('Content-Type', 'text/xml')
        self.end_headers()
        self.wfile.write(xml.encode())


def exercise(home, server):
    env = dict(HOME=home, AWS_ACCESS_KEY_ID='offline', AWS_SECRET_ACCESS_KEY='offline',
               AWS_EC2_METADATA_DISABLED='true', AWS_MAX_ATTEMPTS='1',
               SSL_CERT_FILE='/tls/cert.pem', SSL_CERT_DIR=home)

    def run(code, *args, diagnostic=False):
        p = subprocess.run([BINARY, *args], env=env, cwd=home, capture_output=True,
                           text=True, timeout=20, stdin=subprocess.DEVNULL)
        assert p.returncode == code, (args, p.returncode, p.stdout, p.stderr)
        assert bool(p.stderr) == diagnostic, (args, p.stderr)
        assert 'private-' not in p.stdout + p.stderr
        return p.stdout

    detailed = '--detailed-exitcode'
    snapshot = EAST
    if not PROFILE.startswith('cluster'):
        inventory = ['inventory', 'aws', '--region', 'us-east-1', '--types', 'aws_vpc']
        data = run(0, *inventory)
        assert server.actions == ['GetCallerIdentity', 'DescribeVpcs', 'DescribeVpcs', 'GetCallerIdentity']
        assert json.loads(data) == json.loads(EAST.read_text())
        snapshot = home / 'snapshot.json'
        snapshot.write_text(data)
        server.denied = True
        partial = run(1, *inventory, diagnostic=True)
        assert json.loads(partial)['collections'][0]['status'] == 'denied'
        assert run(3, *inventory, detailed, diagnostic=True) == partial
        denied = home / 'denied.json'
        denied.write_text(partial)
        result = json.loads(run(3, 'compare', snapshot, denied, '--json', detailed))
        assert result['findings'][0]['kind'] == 'unknown'
    else:
        assert not run(1, 'inventory', 'aws', diagnostic=True)
        assert json.loads(run(0, 'inventory', 'kubernetes', '--file',
                              FIXTURES.parents[2] / 'cmd/testdata/inventory/kubernetes.json'))

    before = list(server.actions)
    compare = ['compare', snapshot, OTHER, '--json']
    assert not run(1, *compare, '--report', 'ignored.json', diagnostic=True)
    assert not (home / 'ignored.json').exists()
    assert run(0, *compare) == run(6, *compare, detailed)
    mapped = json.loads(run(0, *compare, '--mapping', MAPPING, detailed))
    assert mapped['compared'] == 2 and [f['kind'] for f in mapped['findings']] == ['expected'] * 2
    assert not run(1, *compare, '--mapping', 'missing.json', detailed, diagnostic=True)
    assert not run(1, *compare, '--mapping', '', detailed, diagnostic=True)
    changed = json.loads(EAST.read_text())
    changed['collections'][0]['resources'][0]['config']['tenancy'] = 'dedicated'
    (home / 'changed.json').write_text(json.dumps(changed))
    drift = ['compare', snapshot, 'changed.json', '--json']
    assert run(0, *drift) == run(2, *drift, detailed)
    assert json.loads(run(0, 'compare', snapshot, snapshot, '--json', detailed))['findings'] == []

    adopt = ['adopt', '--inventory', snapshot, '--state', NETWORK, '--format', 'json']
    report = run(0, *adopt)
    assert report == run(2, *adopt, detailed)
    findings = json.loads(report)['findings']
    assert [f['status'] for f in findings] == ['managed', 'unmanaged']
    assert all('block' not in f for f in findings)
    duplicates = json.loads(run(6, *adopt, '--state', LEGACY, detailed))['findings']
    assert duplicates[0]['status'] == 'duplicate_owners'
    assert [o['state'] for o in duplicates[0]['owners']] == [1, 2]
    target = ['--target', '1:aws_vpc.shared=vpc-11111111111111112']
    suggestions = json.loads(run(0, *adopt, *target, '--target',
                                 '1:aws_vpc.app=vpc-11111111111111111'))['findings']
    assert 'from = module.network.aws_vpc.app' in suggestions[0]['block']
    assert 'to = aws_vpc.shared' in suggestions[1]['block']
    (home / 'old.json').write_text('{"version":3,"modules":[]}')
    assert not run(1, *adopt, '--state', 'old.json', diagnostic=True)
    assert not run(4, 'compare', OTHER, snapshot, '--mapping', MAPPING, detailed, diagnostic=True)
    assert not run(5, *adopt, '--state', 'old.json', detailed, diagnostic=True)
    assert not run(6, *adopt, '--bind', '1:aws:222222222222:us-east-1', detailed, diagnostic=True)
    assert not run(1, *adopt, '--state', 'missing.json', detailed, diagnostic=True)
    assert before == server.actions


if {p.name for p in Path('/sys/class/net').iterdir()} != {'lo'}:
    raise SystemExit('Use workflow.sh: the CLI test requires a loopback-only network')
tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
tls.load_cert_chain('/tls/cert.pem', '/tls/key.pem')
with tempfile.TemporaryDirectory() as temp, HTTPServer(('127.0.0.1', 443), AmazonQuery) as api:
    api.socket = tls.wrap_socket(api.socket, server_side=True)
    api.actions = []
    api.denied = False
    worker = threading.Thread(target=api.serve_forever, daemon=True)
    worker.start()
    try:
        exercise(Path(temp), api)
    finally:
        api.shutdown()
        worker.join()
