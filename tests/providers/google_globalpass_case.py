# SPDX-License-Identifier: Apache-2.0
"""The global pass reads no regional service and reports each of them."""
from google_case import case as networks


def case(key):
    fixture = networks(key)
    return dict(
        fixture,
        args=[arg + ',instances,addresses,cloudtasks,memoryStore' if arg.startswith('--resources=') else arg for arg in fixture['args']],
        outcome={('operator-input', f'google_{kind}'): 1 for kind in (
            'compute_instance', 'compute_address', 'cloud_tasks_queue', 'redis_instance')})
