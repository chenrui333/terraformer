# SPDX-License-Identifier: Apache-2.0
"""Fail a fixture on any unexpected request and deny discovery routes one at a time."""
from contextlib import contextmanager


def strict(config, individually=()):
    """Wrap a path-routed fixture. Call last; later changes to its route still apply.

    A swallowed 403 on a later collection hides behind the first denied one,
    so each path in individually is also denied alone.
    """
    unexpected = []
    config['deny_individually'] = [True, *individually]

    @contextmanager
    def serve(tools, denied):
        from functional import serve as serve_http

        active = {}

        def route(method, host, path, query, headers, body):
            deny = active['server'].deny
            if deny == path or (deny is True and path in config['discovery']):
                return 403, {'error': denied, 'message': denied, 'errors': [denied]}
            response = config['route'](method, host, path, query, headers, body)
            if response is None:
                unexpected.append((method, path, sorted(query)))
            return response

        # The outer handler must not deny by itself: it cannot tell paths apart.
        with serve_http({'route': route, 'discovery': []}) as server:
            active['server'] = server
            yield server
        if unexpected:
            raise RuntimeError(f'unexpected requests: {unexpected}')

    config['serve'] = serve
    return config
