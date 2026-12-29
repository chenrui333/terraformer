#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Run from the repository root. Build and measure native executables serially.
set -euo pipefail
export CGO_ENABLED=0 GOWORK=off GOFLAGS=-p=2
work=$(mktemp -d)
trap 'rm -f "$work/cli" "$work/again"; rmdir "$work"' EXIT
go version
isolated=(python3 -B tests/isolation/run.py --native --)
measure() {
  local profile=$1 expected=$2 tags size
  shift 2
  local args=("$@")
  go run ./build "${args[@]}" -o "$work/cli"
  size=$(wc -c < "$work/cli")
  printf '%s providers=%s bytes=%d sha256=' "$profile" "$expected" "$size"
  shasum -a 256 "$work/cli" | cut -d' ' -f1
  # Verify a second link with a different output path, not just a tag list.
  go run ./build "${args[@]}" -o "$work/again"
  cmp "$work/cli" "$work/again"
  "${isolated[@]}" "$work/cli" version
  tags=$(go version -m "$work/cli" | sed -n 's/^[[:space:]]*build[[:space:]]*-tags=//p')
  [[ ,$tags, == *,tfm_local,* && ,$tags, == *,tfm_select,* ]]
  if [[ $profile == infra-core ]]; then
    [[ ,$tags, == *,tfm_aws_core,* ]]
    "${isolated[@]}" "$work/cli" import aws list
  else
    [[ ,$tags, != *,tfm_aws_core,* ]]
  fi
  TERRAFORMER_TEST_PROVIDERS="$expected" bash tests/isolation/go-test.sh -trimpath -tags="$tags" -count=1 \
    -run '^(TestOperationsProfile|TestLocalOnly.*|TestPlanOwnershipAndReservation|TestAWS.*)$' ./cmd ./terraformutils/terraformoutput
  if [[ ${PROFILE_LINK_REPORT:-} == 1 ]]; then
    bash build/profile-linkage.sh "$profile" "$tags"
    if [[ $profile == cluster ]]; then
      bash build/profile-linkage.sh helm-only "${tags/,tfm_kubernetes/}"
    fi
  fi
}
measure infra aws,cloudflare,datadog,github -profile infra
measure infra-core aws,cloudflare,datadog,github -profile infra -aws-core
measure cluster helm,kubernetes -profile cluster
measure cluster-identity helm,kubernetes,okta,vault -profile cluster -with vault,okta
