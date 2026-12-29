#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Run a Linux binary with ordinary AWS hostnames, loopback TLS and no egress.
set -euo pipefail
binary=$(realpath "${1:?pass a compiled Linux Terraformer binary}")
profile=${2:?pass the build profile}
cd "$(dirname "$0")/../.."
work=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/cli.XXXXXXXX")
child=
# Also after a signal. The child removes its containers before it ends.
cleanup() {
  if [[ -n $child ]] && kill "$child" 2>/dev/null; then wait "$child" || true; fi
  rm -rf "$work"
}
trap cleanup EXIT
hosts=()
san=DNS:localhost
for host in sts.us-east-1.amazonaws.com ec2.us-east-1.amazonaws.com; do
  hosts+=(--host "$host")
  san+=",DNS:$host"
done
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=localhost' \
  -addext "subjectAltName=$san" -keyout "$work/key.pem" -out "$work/cert.pem" 2>/dev/null

python3 -B tests/isolation/run.py "${hosts[@]}" \
  --mount "$work:/tls" --mount "$binary:/tools/terraformer" \
  --mount "$PWD/tools/migration-html:/tools/migration-html" \
  --mount "$PWD/docs/inventory-capabilities.md:/docs/inventory-capabilities.md" \
  --mount "$PWD/docs/migration-walkthroughs.md:/docs/migration-walkthroughs.md" \
  --mount "$PWD/tests/cli:/tests/cli" --mount "$PWD/cmd/testdata/inventory:/cmd/testdata/inventory" \
  --mount "$PWD/cmd/testdata/compare:/cmd/testdata/compare" \
  --mount "$PWD/internal/adoption/testdata/workspaces:/internal/adoption/testdata/workspaces" \
  -- python3 -B /tests/cli/workflow.py /tools/terraformer "$profile" &
child=$!
wait "$child"
