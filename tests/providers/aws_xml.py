# SPDX-License-Identifier: Apache-2.0
"""Render AWS Query responses from nested Python values."""

from html import escape


def xml(**fields):
    return "".join(f"<{name}>{render(value)}</{name}>" for name, value in fields.items() if value is not None)


def render(value):
    if isinstance(value, dict):
        return xml(**value)
    if isinstance(value, list):
        # Lists hold elements already named by items().
        return "".join(value)
    if isinstance(value, bool):
        return str(value).lower()
    return escape(str(value))


def items(name, *values):
    return [xml(**{name: value}) for value in values]
