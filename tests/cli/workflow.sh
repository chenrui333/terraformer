#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Run a Linux binary with ordinary AWS hostnames, loopback TLS and no egress.
set -euo pipefail
binary=$(realpath "${1:?pass a compiled Linux Terraformer binary}")
profile=${2:?pass the build profile}
cd "$(dirname "$0")/../.."
work=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/cli.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
hosts=()
san=DNS:localhost
for host in sts.us-east-1.amazonaws.com ec2.us-east-1.amazonaws.com; do
  hosts+=(--add-host "$host:127.0.0.1")
  san+=",DNS:$host"
done
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=localhost' \
  -addext "subjectAltName=$san" -keyout "$work/key.pem" -out "$work/cert.pem" 2>/dev/null

docker run --rm --network=none --cap-drop=ALL --security-opt=no-new-privileges --read-only \
  --user "$(id -u):$(id -g)" --sysctl net.ipv4.ip_unprivileged_port_start=0 \
  --tmpfs /tmp:rw,noexec,nosuid,size=32m "${hosts[@]}" \
  -v "$work:/tls:ro" -v "$binary:/tools/terraformer:ro" \
  -v "$PWD/tools/migration-html:/tools/migration-html:ro" \
  -v "$PWD/docs/inventory-capabilities.md:/docs/inventory-capabilities.md:ro" \
  -v "$PWD/docs/migration-walkthroughs.md:/docs/migration-walkthroughs.md:ro" \
  -v "$PWD/tests/cli:/tests/cli:ro" -v "$PWD/cmd/testdata/inventory:/cmd/testdata/inventory:ro" \
  -v "$PWD/cmd/testdata/compare:/cmd/testdata/compare:ro" \
  -v "$PWD/internal/adoption/testdata/workspaces:/internal/adoption/testdata/workspaces:ro" \
  python:3.13-slim-bookworm@sha256:f0fa218d5b06f9b9235024fa061cde2cb141f726de52134471053d2d9b5324a3 \
  python3 -B /tests/cli/workflow.py /tools/terraformer "$profile"
