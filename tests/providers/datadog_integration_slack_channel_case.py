# SPDX-License-Identifier: Apache-2.0
"""Account-scoped Slack channel discovery and composite ID refresh."""
from datadog_case import datadog_case


def case(key):
    account = 'fixture-workspace'
    base = f'/api/v1/integration/slack/configuration/accounts/{account}/channels'
    channel = {
        'name': '#fixture-alerts',
        'display': {'message': True, 'notified': False, 'snapshot': False, 'tags': True, 'mute_buttons': True},
    }
    # The loopback handler unquotes the path after URL parsing (%23 becomes #).
    detail = f"{base}/{channel['name']}"

    def get(path, query):
        if path == base and not query:
            return [channel]
        if path == detail and not query:
            return channel
        return None

    return datadog_case(
        key, 'integration_slack_channel', [f"{account}:{channel['name']}"], [base], [detail], get,
        filters=[f'--filter=Type=integration_slack_channel;Name=account_name;Value={account}'],
    )
