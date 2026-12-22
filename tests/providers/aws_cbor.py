# SPDX-License-Identifier: Apache-2.0
"""The subset of CBOR (RFC 8949) used by AWS Smithy RPC v2 services."""

import struct


def dumps(value):
    def head(major, size):
        if size < 24:
            return bytes([major << 5 | size])
        for info, width in ((24, 1), (25, 2), (26, 4), (27, 8)):
            if size < 1 << 8 * width:
                return bytes([major << 5 | info]) + size.to_bytes(width, "big")
        raise ValueError("integer is too large")

    if value is None or isinstance(value, bool):
        return {None: b"\xf6", False: b"\xf4", True: b"\xf5"}[value]
    if isinstance(value, int):
        return head(0, value) if value >= 0 else head(1, -1 - value)
    if isinstance(value, float):
        return b"\xfb" + struct.pack(">d", value)
    if isinstance(value, str):
        raw = value.encode()
        return head(3, len(raw)) + raw
    if isinstance(value, list):
        return head(4, len(value)) + b"".join(map(dumps, value))
    if isinstance(value, dict):
        return head(5, len(value)) + b"".join(dumps(k) + dumps(v) for k, v in value.items())
    raise TypeError(type(value).__name__)


def loads(raw):
    pos = 0
    end = object()

    def take(size):
        nonlocal pos
        if pos + size > len(raw):
            raise ValueError("truncated CBOR")
        pos += size
        return raw[pos - size:pos]

    def item():
        major, info = divmod(take(1)[0], 32)
        if major == 7:
            if info in (20, 21, 22):
                return {20: False, 21: True, 22: None}[info]
            if info in (26, 27):
                return struct.unpack(">f" if info == 26 else ">d", take(4 if info == 26 else 8))[0]
            if info == 31:
                return end
            raise ValueError("unsupported simple value")
        if info == 31:
            size = None
        elif info < 24:
            size = info
        elif info < 28:
            size = int.from_bytes(take(1 << info - 24), "big")
        else:
            raise ValueError("reserved CBOR length")
        if major in (0, 1):
            return size if major == 0 else -1 - size
        if major in (2, 3) and size is not None:
            data = take(size)
            return data.decode() if major == 3 else data
        if major in (4, 5):
            values = []
            while size is None or len(values) < size * (major - 3):
                value = item()
                if value is end:
                    if size is not None:
                        raise ValueError("unexpected break")
                    break
                values.append(value)
            return values if major == 4 else dict(zip(values[::2], values[1::2], strict=True))
        raise ValueError(f"unsupported CBOR major type {major}")

    result = item()
    if pos != len(raw):
        raise ValueError("trailing CBOR data")
    return result
