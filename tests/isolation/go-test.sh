#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# go test on Linux, but each test binary runs without a network, with an empty
# home and with only the variables in variables.txt. Go compiles before that.
set -euo pipefail
exec go test -exec "$(cd "$(dirname "$0")" && pwd)/run.py --native --" "$@"
