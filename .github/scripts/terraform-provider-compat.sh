#!/usr/bin/env bash
set -euo pipefail

# This test only reads public version lists from registry.terraform.io, so it
# needs a network. It starts no plugin and gets nothing else from the environment.
GOWORK="${GOWORK:-off}" go test -exec 'env -i HOME=/nonexistent TERRAFORMER_PROVIDER_COMPAT_TEST=1' \
  ./cmd -run '^TestProviderRegistryCompatibility$' -count=1 -v
