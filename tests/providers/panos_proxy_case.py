# SPDX-License-Identifier: Apache-2.0
"""A proxy password, which the provider reads as a placeholder. Only the telemetry settings can be imported."""
from panos_settings_case import TELEMETRY, settings_case


def case(key):
    password = 'fixture-encrypted-proxy-password'
    fixture = settings_case(key, '<secure-proxy-server>proxy.example.test</secure-proxy-server><secure-proxy-port>3128</secure-proxy-port>'
                            f'<secure-proxy-user>edge</secure-proxy-user><secure-proxy-password>{password}</secure-proxy-password>',
                            {'panos_telemetry': ['192.0.2.10']})
    # No plan contains the settings, but the import reads them.
    return {**fixture, 'reads': [TELEMETRY], 'sensitive': [*fixture['sensitive'], password]}
