#!/usr/bin/env bash
# Download the public version lists of the registry, then compare them without a network.
set -euo pipefail

export GOWORK="${GOWORK:-off}"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
python3 -B tests/isolation/fetch.py versions "$work/versions.json"
go test -c -o "$work/cmd.test" ./cmd
TERRAFORMER_REGISTRY_VERSIONS="$work/versions.json" python3 -B tests/isolation/run.py --native --mount "$work/versions.json" \
  -- "$work/cmd.test" -test.run '^TestProviderRegistryCompatibility$' -test.v
