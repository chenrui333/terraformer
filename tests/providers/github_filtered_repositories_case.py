# SPDX-License-Identifier: Apache-2.0
"""Intersect repository selectors and refresh a second-page protection pattern."""
from github_repositories_case import case as repositories


def case(key):
    return repositories(key, filtered=True)
