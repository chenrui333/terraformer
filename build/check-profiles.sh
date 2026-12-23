#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Run from the repository root. Build and measure native executables serially.
set -euo pipefail
export CGO_ENABLED=0 GOWORK=off GOFLAGS=-p=2
work=$(mktemp -d)
trap 'rm -f "$work/cli" "$work/again"; rmdir "$work"' EXIT
go version
measure() {
  local profile=$1 expected=$2 extras=${3:-} tags size
  local args=(-profile "$profile" -with "$extras")
  go run ./build "${args[@]}" -o "$work/cli"
  size=$(wc -c < "$work/cli")
  printf '%s providers=%s bytes=%d sha256=' "$profile" "$expected" "$size"
  shasum -a 256 "$work/cli" | cut -d' ' -f1
  # Verify a second link with a different output path, not just a tag list.
  go run ./build "${args[@]}" -o "$work/again"
  cmp "$work/cli" "$work/again"
  "$work/cli" version
  tags=$(go version -m "$work/cli" | sed -n 's/^[[:space:]]*build[[:space:]]*-tags=//p')
  [[ ,$tags, == *,tfm_local,* && ,$tags, == *,tfm_select,* ]]
  TERRAFORMER_TEST_PROVIDERS="$expected" go test -trimpath -tags="$tags" -count=1 \
    -run '^(TestOperationsProfile|TestLocalOnly.*|TestPlanOwnershipAndReservation)$' ./cmd ./terraformutils/terraformoutput
}
measure infra aws,cloudflare,datadog,github
measure cluster helm,kubernetes
measure cluster helm,kubernetes,okta,vault vault,okta
