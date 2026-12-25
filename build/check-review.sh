#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Run from the repository root. Optionally compare with an existing native CLI.
set -euo pipefail
export CGO_ENABLED=0 GOWORK=off
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
review=$work/terraformer-review
go build -mod=readonly -trimpath -buildvcs=false -ldflags='-s -w' -o "$review" ./cmd/review
go list -mod=readonly -deps ./cmd/review > "$work/packages"
# No provider adapters, plugin clients, cloud SDKs or state publication stack.
if grep -E '^(github.com/chenrui333/terraformer/(providers|terraformutils)(/|$)|github.com/(aws/|Azure/|hashicorp/(terraform|go-plugin))|cloud.google.com/|google.golang.org/api/|k8s.io/client-go/)' "$work/packages"; then
  echo 'unexpected review dependency' >&2
  exit 1
fi
printf 'review bytes=%s packages=%s\n' "$(wc -c < "$review")" "$(wc -l < "$work/packages")"
go version -m "$review"
for command in import plan inventory recover; do
  if "$review" "$command" --help > "$work/out" 2> "$work/err" || ! grep -q 'unknown command' "$work/err"; then
    echo "unexpected command: $command" >&2
    exit 1
  fi
done
executables=("$review")
for binary in "$@"; do
  executables+=("$(realpath "$binary")")
done
check() {
  local want=$1 field=$2 exe status
  shift 2
  for exe in "${executables[@]}"; do
    status=0
    "$exe" "$@" > "$work/out" || status=$?
    [[ $status == "$want" ]]
    jq -e "$field" "$work/out" >/dev/null
    if [[ $exe == "$review" ]]; then
      mv "$work/out" "$work/reference"
    else
      cmp "$work/reference" "$work/out"
    fi
  done
  printf '%s exit=%d OK\n' "$1" "$want"
}
cd tests/cli/migrations/partial
check 0 '.edges | length > 0' graph --inventory source.json
scope=aws/111111111111/us-east-1
check 0 '(.path | length == 2) and (.edges | length == 1)' graph --inventory source.json \
  --root "$scope/aws_vpc/vpc-0abcdef1234567890" --reverse --depth=1 \
  --to "$scope/aws_subnet/subnet-0abcdef1234567890"
check 3 '.findings | length > 0' adopt --inventory source.json --state state1.json \
  --state state2.json --mapping workspaces.json --format json --detailed-exitcode
check 3 '.findings | length > 0' compare source.json destination.json \
  --mapping mapping.json --json --detailed-exitcode
assessment=(migration-review --source source.json --destination destination.json \
  --mapping mapping.json --state state1.json --state state2.json \
  --workspaces workspaces.json --detailed-exitcode)
check 3 '.exit_code == 3 and (.edges | length == 4)' "${assessment[@]}"

# Simulate the destination VPC gaining an owner between private reviews.
# The legacy inventories cannot establish freshness, even with a new state.
jq '.lineage = "68586742-39d1-4e74-9b88-6d05f183e416" |
    .resources |= map(select(.type == "aws_vpc")) |
    .resources[0].instances[0].attributes.id = "vpc-0abcdef1234567891"' \
  state2.json > "$work/owned.json"
jq '.serial -= 1 | .resources = []' "$work/owned.json" > "$work/empty.json"
for state in empty owned; do
  check 3 '.version == 2 and .destination.observation.account == "222222222222"' \
    "${assessment[@]}" --show-identities --destination-state "$work/$state.json" \
    --destination-bind 1:aws:222222222222:us-east-1
  mv "$work/reference" "$work/$state-review.json"
done
check 3 '.exit_code == 3 and all(.events[]; has("key") | not) and
  any(.events[]; .kind == "freshness_unverified") and
  any(.events[]; .side == "destination" and .type == "aws_vpc" and .kind == "ownership_changed")' \
  migration-diff --before "$work/empty-review.json" --after "$work/owned-review.json" --detailed-exitcode
