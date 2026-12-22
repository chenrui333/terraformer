# SPDX-License-Identifier: Apache-2.0
"""RouterOS API over TLS: DHCP lease discovery and provider reads by .id."""
from socketserver import StreamRequestHandler


HOST = 'router.fixture.test'
USER = 'fixture-reader'
PASSWORD = 'mikrotik-fixture-password'
DENIAL = 'mikrotik-fixture-denied'
PRINT = '/ip/dhcp-server/lease/print'
# The host name alone does not uniquely identify a lease.
LEASES = {
    '*A': ('192.0.2.10', '02:00:00:00:00:0A', False),
    '*B': ('192.0.2.11', '02:00:00:00:00:0B', True),
}


def sentence(*words):
    # All fixture words use RouterOS's one-byte length form (< 128 bytes).
    return b''.join(bytes([len(word)]) + word.encode('ascii') for word in words) + b'\x00'


class RouterOSHandler(StreamRequestHandler):
    def read_sentence(self):
        words = []
        while size := self.rfile.read(1):
            if size == b'\x00':
                return words
            if size[0] >= 128:
                raise ValueError('unexpected long RouterOS word')
            words.append(self.rfile.read(size[0]).decode('ascii'))
        return None

    def handle(self):
        if self.read_sentence() != ['/login', '=name=' + USER, '=password=' + PASSWORD]:
            raise ValueError('unexpected RouterOS login')
        self.wfile.write(sentence('!done'))
        while request := self.read_sentence():
            if request == [PRINT]:
                self.server.requests.append(PRINT)
                if self.server.denies(PRINT):
                    self.wfile.write(sentence('!trap', '=message=' + DENIAL) + sentence('!done'))
                    continue
                ids = LEASES
            elif len(request) == 2 and request[0] == PRINT and request[1].startswith('?.id='):
                lease_id = request[1].removeprefix('?.id=')
                if lease_id not in LEASES:
                    raise ValueError('unexpected RouterOS lease ID')
                self.server.requests.append(PRINT + request[1])
                ids = [lease_id]
            else:
                raise ValueError('unexpected RouterOS command')
            for lease_id in ids:
                address, mac, blocked = LEASES[lease_id]
                self.wfile.write(sentence('!re', '=.id=' + lease_id, '=address=' + address,
                                          '=mac-address=' + mac, '=block-access=' + str(blocked).lower(),
                                          '=dynamic=false', '=host-name=workstation', '=comment=reserved'))
            self.wfile.write(sentence('!done'))


def identity(kind, attrs):
    if (attrs['address'], attrs['macaddress'], attrs['blocked']) != LEASES[attrs['id']]:
        raise RuntimeError(f'incorrect {kind} reservation for {attrs["id"]}')
    return attrs['id']


def case(key):
    return {
        'args': [key, '--resources=dhcp_lease'],
        'hosts': [HOST], 'handler': RouterOSHandler,
        'env': {'MIKROTIK_HOST': f'{HOST}:443', 'MIKROTIK_USER': USER, 'MIKROTIK_PASSWORD': PASSWORD,
                'MIKROTIK_TLS': 'true', 'MIKROTIK_CA_CERTIFICATE': '/tools/cert.pem'},
        'sensitive': [PASSWORD, DENIAL],
        'discovery': [PRINT], 'reads': [PRINT + '?.id=' + lease_id for lease_id in LEASES],
        'identity': identity, 'expected': {'mikrotik_dhcp_lease': sorted(LEASES)},
    }
