# SPDX-License-Identifier: Apache-2.0
"""Xen Orchestra JSON-RPC over the harness's loopback-only TLS socket."""
from base64 import b64encode
from hashlib import sha1
from http.server import BaseHTTPRequestHandler
import json
from struct import pack, unpack

from functional import DENIED


HOST = 'xo.fixture.test'
EMAIL = 'fixture-reader@xo.fixture.test'
PASSWORD = 'fixture-xo-password'
TOKEN = 'fixture-xo-token'
SUBJECT = '87384655-5551-458a-8d99-e092fdac4e44'
OBJECT = '8f81a916-c694-42e2-97ae-723b70c2f314'
INVENTORY = {
    'acl.get': [
        {'id': 'acl-view', 'subject': SUBJECT, 'object': OBJECT, 'action': 'viewer'},
        {'id': 'acl-custom', 'subject': SUBJECT, 'object': OBJECT, 'action': 'custom'},
    ],
    'resourceSet.getAll': [
        {'id': 'set-east', 'name': 'shared', 'subjects': [SUBJECT], 'objects': [OBJECT],
         'limits': {'cpus': {'total': 8, 'available': 2}, 'memory': {'total': 8589934592}}},
        {'id': 'set-west', 'name': 'shared', 'limits': {'disk': {'total': 17179869184}}},
        {'id': 'set-unlimited', 'name': 'unlimited', 'limits': {}},
    ],
}


class XenHandler(BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'

    def log_message(self, *args):
        pass

    def do_GET(self):
        if self.path != '/api/' or self.headers.get('Upgrade', '').lower() != 'websocket':
            raise ValueError('unexpected Xen Orchestra HTTP request')
        key = self.headers['Sec-WebSocket-Key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11'
        self.send_response(101)
        self.send_header('Upgrade', 'websocket')
        self.send_header('Connection', 'Upgrade')
        self.send_header('Sec-WebSocket-Accept', b64encode(sha1(key.encode()).digest()).decode())
        self.end_headers()
        self.close_connection = True

        # The two SDKs use the same collection calls but different login methods.
        # Keep the role on the socket so discovery cannot count as plugin refresh.
        role = None
        while header := self.rfile.read(2):
            opcode, length = header
            if opcode == 0x88:
                return
            # Both clients send small, masked, unfragmented text frames.
            if opcode != 0x81 or not 128 <= length < 255:
                raise ValueError('unexpected Xen Orchestra WebSocket frame')
            size = unpack('>H', self.rfile.read(2))[0] if length == 254 else length & 127
            mask = self.rfile.read(4)
            body = bytes(byte ^ mask[i % 4] for i, byte in enumerate(self.rfile.read(size)))
            request = json.loads(body)
            method = request['method']
            reply = {'jsonrpc': '2.0', 'id': request['id']}
            if role is None and method in ('session.signInWithPassword', 'session.signIn'):
                if request['params'] != {'email': EMAIL, 'password': PASSWORD}:
                    raise ValueError('unexpected Xen Orchestra credentials')
                role = 'discovery' if method == 'session.signInWithPassword' else 'provider'
                reply['result'] = {'id': SUBJECT, 'email': EMAIL}
            elif role == 'provider' and method == 'token.create':
                reply['result'] = TOKEN
            elif role and method in INVENTORY:
                self.server.requests.append(f'{role}:{method}')
                if self.server.denies(f'{role}:{method}'):
                    reply['error'] = {'code': 2, 'message': 'permission denied', 'data': {'reason': DENIED}}
                else:
                    reply['result'] = INVENTORY[method]
            else:
                raise ValueError(f'unexpected Xen Orchestra method: {method}')
            data = json.dumps(reply).encode()
            prefix = bytes([len(data)]) if len(data) < 126 else pack('>BH', 126, len(data))
            self.wfile.write(b'\x81' + prefix + data)


def case(key):
    return {
        'args': [key, '--resources=acl,resource_set'],
        'env': {'XOA_URL': f'wss://{HOST}', 'XOA_USER': EMAIL, 'XOA_PASSWORD': PASSWORD},
        'sensitive': [EMAIL, PASSWORD, TOKEN],
        'hosts': [HOST],
        'handler': XenHandler,
        'expected': {'xenorchestra_acl': ['acl-view'], 'xenorchestra_resource_set': ['set-east', 'set-west']},
        'discovery': [f'discovery:{method}' for method in INVENTORY],
        'reads': [f'provider:{method}' for method in INVENTORY],
    }
