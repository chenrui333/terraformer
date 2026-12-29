#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# go test, but each test binary runs without a network, with an empty home and
# with only the variables in variables.txt. Go compiles before that. It needs
# Linux with sudo, or macOS.
set -euo pipefail
for argument in $(go env GOFLAGS) "$@"; do
  case "$argument" in
    -args|--args) break ;;
    -exec|-exec=*|--exec|--exec=*|-toolexec|-toolexec=*|--toolexec|--toolexec=*|-c|-c=*|--c|--c=*)
      echo "go-test.sh: $argument could run a test without isolation" >&2
      exit 64
      ;;
  esac
done
# Go splits the value like a shell, so quote the path.
exec go test -exec "'$(cd "$(dirname "$0")" && pwd)/run.py' --native --" "$@"
