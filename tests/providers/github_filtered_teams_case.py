# SPDX-License-Identifier: Apache-2.0
"""Scope a team grant without organization-wide or member list permissions."""
from github_case import case as teams


def case(key):
    return teams(key, filtered=True)
