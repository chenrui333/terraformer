#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# go test, but each test binary runs without a network, with an empty home and
# with only the variables in variables.txt. Go compiles before that. It needs
# Linux with sudo, or macOS.
set -euo pipefail
exec go test -exec "$(cd "$(dirname "$0")" && pwd)/run.py --native --" "$@"
