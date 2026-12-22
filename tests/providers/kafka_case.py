# SPDX-License-Identifier: Apache-2.0
"""Read-only Kafka protocol fixture for topic and ACL discovery and refresh."""
from socketserver import StreamRequestHandler
from struct import pack, unpack, unpack_from


HOST = 'kafka.fixture.test'
TOPIC = 'orders.events'
# Kafka 2.0 request versions, plus the initial Sarama ApiVersions v3 handshake.
METADATA, API_VERSIONS, DESCRIBE_ACLS, DESCRIBE_CONFIGS = 3, 18, 29, 32
VERSIONS = {METADATA: 6, API_VERSIONS: 3, DESCRIBE_ACLS: 1, DESCRIBE_CONFIGS: 2}


def string(text):
    data = text.encode()
    return pack('>h', len(data)) + data


def api_versions(version):
    # Sarama negotiates with compact arrays and empty tagged fields (v3).
    # Mongey also explicitly queries the broker with the original v0 layout.
    if version == 3:
        keys = b''.join(pack('>hhhB', key, 0, maximum, 0) for key, maximum in VERSIONS.items())
        return pack('>hB', 0, len(VERSIONS) + 1) + keys + pack('>iB', 0, 0)
    if version == 0:
        keys = b''.join(pack('>hhh', key, 0, maximum) for key, maximum in VERSIONS.items())
        return pack('>hi', 0, len(VERSIONS)) + keys
    raise ValueError(f'unexpected ApiVersions v{version}')


def metadata(deny):
    # One broker, also the controller. No rack, one replica and ISR per partition.
    broker = pack('>i', 1) + string(HOST) + pack('>ih', 443, -1)
    header = pack('>ii', 0, 1) + broker + string('fixture') + pack('>ii', 1, 2)

    def partition(index):
        return pack('>hiiiiiii', 0, index, 1, 1, 1, 1, 1, 0)

    topic = pack('>h', 29 if deny else 0) + string(TOPIC) + pack('>?i', False, 0 if deny else 2)
    internal = pack('>h', 0) + string('__consumer_offsets') + pack('>?i', True, 1) + partition(0)
    return header + topic + (b'' if deny else partition(0) + partition(1)) + internal


def describe_configs(deny):
    # Dynamic topic override and a broker default; only the former is managed.
    def entry(key, value, source):
        return string(key) + string(value) + pack('>?b?i', False, source, False, 0)

    if deny:
        return pack('>iihhb', 0, 1, 29, -1, 2) + string(TOPIC) + pack('>i', 0)
    return (pack('>iihhb', 0, 1, 0, -1, 2) + string(TOPIC) + pack('>i', 2)
            + entry('retention.ms', '3600000', 1) + entry('cleanup.policy', 'delete', 5))


def describe_acls(resource_type, deny):
    header = pack('>ihh', 0, 31 if deny else 0, -1)
    if resource_type != 2 or deny:
        return header + pack('>i', 0)
    # One literal Topic ACL: Write / Allow.
    return (header + pack('>ib', 1, 2) + string(TOPIC) + pack('>bi', 3, 1)
            + string('User:producer') + string('*') + pack('>bb', 4, 3))


class KafkaHandler(StreamRequestHandler):
    def handle(self):
        while prefix := self.rfile.read(4):
            size, = unpack('>i', prefix)
            if not 10 <= size <= 65536:
                raise ValueError('unexpected Kafka frame size')
            frame = self.rfile.read(size)
            key, version, correlation, length = unpack_from('>hhih', frame)
            client = frame[10:10 + length].decode()
            body = frame[10 + length:]
            response = self.response(key, version, client, body)
            self.wfile.write(pack('>ii', len(response) + 4, correlation) + response)

    def denied(self, operation):
        self.server.requests.append(operation)
        return self.server.denies(operation)

    def response(self, key, version, client, body):
        if key == API_VERSIONS:
            return api_versions(version)
        if version != VERSIONS.get(key):
            raise ValueError(f'unexpected Kafka API {key} v{version}')
        if key == METADATA:
            return metadata(self.denied(f'{client}:Metadata'))
        if key == DESCRIBE_CONFIGS and body.startswith(pack('>ib', 1, 2) + string(TOPIC)):
            return describe_configs(self.denied(f'{client}:DescribeConfigs:{TOPIC}'))
        if key == DESCRIBE_ACLS:
            return describe_acls(body[0], body[0] == 2 and self.denied(f'{client}:DescribeAcls:Topic'))
        raise ValueError(f'unexpected request for Kafka API {key}')


def case(key):
    return {
        'args': [key, '--resources=topics,acls'],
        'env': {'KAFKA_BOOTSTRAP_SERVERS': f'{HOST}:443', 'KAFKA_VERSION': '2.0.0'},
        'hosts': [HOST],
        'handler': KafkaHandler,
        'expected': {'kafka_topic': [TOPIC], 'kafka_acl': [f'User:producer|*|Write|Allow|Topic|{TOPIC}|Literal']},
        # Do not let Terraformer's own config/ACL reads satisfy provider refresh.
        'discovery': ['terraformer-kafka:Metadata', f'terraformer-kafka:DescribeConfigs:{TOPIC}',
                      'terraformer-kafka:DescribeAcls:Topic'],
        'reads': [f'terraform-provider-kafka:DescribeConfigs:{TOPIC}', 'terraform-provider-kafka:DescribeAcls:Topic'],
    }
