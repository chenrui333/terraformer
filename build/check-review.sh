#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Run from the repository root. Optionally compare with an existing native CLI.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
review=$work/terraformer-review
bash build/build-review.sh "$review"
go version -m "$review"

# Keep the opt-in release check working before anyone needs it.
target=$(go env GOOS)-$(go env GOARCH)
mkdir "$work/smoke"
cp "$review" "$work/smoke/terraformer-review-$target"
sum=$(python3 -c 'import hashlib, sys; print(hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest())' "$review")
printf '%s  terraformer-review-%s\n' "$sum" "$target" > "$work/smoke/SHA256SUMS"
python3 -B .github/scripts/smoke-review.py "$work/smoke" "$target" dev unknown "$@"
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

# Compare Cobra's local flags, including types and defaults, not the main
# binary's inherited import-only --report flag or binary-specific examples.
for command in graph compare adopt migration-review migration-diff assess upgrade-review version; do
  for exe in "${executables[@]}"; do
    "$exe" "$command" --help | awk '/^Global Flags:/{exit} /^Flags:/{flags=1} flags && /--/' > "$work/flags"
    grep -q -- '--help' "$work/flags"
    if [[ $exe == "$review" ]]; then
      mv "$work/flags" "$work/reference"
    else
      diff -u "$work/reference" "$work/flags"
    fi
  done
done

# Report warm process startup, not a timing threshold on shared runners.
TIMEFORMAT='%3R'
for exe in "${executables[@]}"; do
  elapsed=$( { time for _ in 1 2 3 4 5; do "$exe" version >/dev/null || exit 1; done; } 2>&1 )
  printf '* %s: %s bytes; five version invocations: %s s\n' \
    "${exe##*/}" "$(wc -c < "$exe")" "$elapsed" | tee -a "${GITHUB_STEP_SUMMARY:-/dev/null}"
done

check() {
  local want=$1 field=$2 exe status
  shift 2
  for exe in "${executables[@]}"; do
    status=0
    "$exe" "$@" > "$work/out" 2> "$work/err" || status=$?
    if [[ $status != "$want" ]]; then
      printf '%s %s: expected exit %d, got %d\n' "$exe" "$1" "$want" "$status" >&2
      cat "$work/err" >&2
      exit 1
    fi
    if [[ $field == error ]]; then
      [[ ! -s $work/out && -s $work/err ]]
      mv "$work/err" "$work/out"
    else
      [[ ! -s $work/err ]]
      jq -e "$field" "$work/out" >/dev/null
    fi
    if [[ $exe == "$review" ]]; then
      mv "$work/out" "$work/reference"
    else
      cmp "$work/reference" "$work/out"
    fi
  done
  printf '%s exit=%d OK\n' "$1" "$want"
}
eks=cmd/testdata/compare
compare=(compare "$eks/eks-east.json" "$eks/eks-west.json" --json)
mapped=("${compare[@]}" --mapping "$eks/eks-pairs.json")
check 0 '.compared == 2' "${mapped[@]}"
mv "$work/reference" "$work/default.json"
check 2 'any(.findings[]; .kind == "drift" and .field == "capacity_type")' "${mapped[@]}" --detailed-exitcode
cmp "$work/default.json" "$work/reference"
check 6 '.compared == 0 and any(.findings[]; .kind == "ambiguous")' "${compare[@]}" --detailed-exitcode
check 4 error compare "$eks/eks-west.json" "$eks/eks-east.json" --mapping "$eks/eks-pairs.json" --detailed-exitcode
printf '{"version":3,"modules":[]}\n' > "$work/old.json"
cd tests/cli/migrations/partial
check 5 error adopt --inventory source.json --state "$work/old.json" --detailed-exitcode
check 1 error graph --inventory source.json --format invalid
check 0 '.version == 1 and (.nodes | length > 0) and (.edges | length > 0)' graph --inventory source.json
scope=aws/111111111111/us-east-1
check 0 '(.path | length == 2) and (.edges | length == 1)' graph --inventory source.json \
  --root "$scope/aws_vpc/vpc-0abcdef1234567890" --reverse --depth=1 \
  --to "$scope/aws_subnet/subnet-0abcdef1234567890"
check 3 '.version == 1 and (.findings | length > 0)' adopt --inventory source.json --state state1.json \
  --state state2.json --mapping workspaces.json --format json --detailed-exitcode
check 3 '.findings | length > 0' compare source.json destination.json \
  --mapping mapping.json --json --detailed-exitcode
assessment=(migration-review --source source.json --destination destination.json \
  --mapping mapping.json --state state1.json --state state2.json \
  --workspaces workspaces.json --detailed-exitcode)
check 3 '.version == 1 and .exit_code == 3 and (.edges | length == 4) and
  all(.nodes[]; has("key") | not)' "${assessment[@]}"

# Simulate the destination VPC gaining an owner between private reviews.
# The legacy inventories cannot establish freshness, even with a new state.
jq '.lineage = "68586742-39d1-4e74-9b88-6d05f183e416" |
    .resources |= map(select(.type == "aws_vpc")) |
    .resources[0].instances[0].attributes.id = "vpc-0abcdef1234567891"' \
  state2.json > "$work/owned.json"
jq '.serial -= 1 | .resources = []' "$work/owned.json" > "$work/empty.json"
for state in empty owned; do
  check 3 '.version == 2 and .exit_code == 3 and .destination.version == 1 and
    .destination.observation.account == "222222222222"' \
    "${assessment[@]}" --show-identities --destination-state "$work/$state.json" \
    --destination-bind 1:aws:222222222222:us-east-1
  mv "$work/reference" "$work/$state-review.json"
done
check 3 '.version == 1 and .exit_code == 3 and all(.events[]; has("key") | not) and
  any(.events[]; .kind == "freshness_unverified") and
  any(.events[]; .side == "destination" and .type == "aws_vpc" and .kind == "ownership_changed")' \
  migration-diff --before "$work/empty-review.json" --after "$work/owned-review.json" --detailed-exitcode

# Both binaries must print the same verdict and accept each other's baseline.
jq -n --arg state "$work/owned.json" --arg previous "$work/empty-review.json" '{version: 1,
  source: {inventory: "source.json", states: ["state1.json", "state2.json"], workspaces: "workspaces.json"},
  destination: {inventory: "destination.json", states: [$state], bindings: ["1:aws:222222222222:us-east-1"]},
  mapping: "mapping.json", previous: $previous} |
  (.source, .destination).inventory |= "\(env.PWD)/\(.)" | .mapping |= "\(env.PWD)/\(.)" |
  .source.workspaces |= "\(env.PWD)/\(.)" | .source.states[] |= "\(env.PWD)/\(.)"' > "$work/manifest.json"
check 7 '.version == 1 and .readiness == "incomplete" and .change == "changed" and
  .recurring_blockers.count > 0 and .ownership_conflicts.count > 0 and (.plan.waves | length > 0) and
  .gates == [{"name": "ownership-conflicts", "result": "fail", "count": .ownership_conflicts.count}]' \
  assess --manifest "$work/manifest.json" --fail-on ownership-conflicts
check 1 error assess --manifest "$work/manifest.json" --fail-on stale-evidence

# An upgrade that renames a VPC, next to a plan that destroys it.
for side in old new; do
  mkdir "$work/$side"
  printf 'resource "aws_vpc" "%s" {\n  cidr_block = "10.0.0.0/16"\n}\n' "$side" > "$work/$side/vpc.tf"
  jq -n --arg name "$side" '{version: 4, resources: [{mode: "managed", type: "aws_vpc", name: $name,
    instances: [{attributes: {id: "vpc-0abcdef1234567890"}}]}]}' > "$work/$side/terraform.tfstate"
done
jq -n '{format_version: "1.2", terraform_version: "1.15.0", planned_values: {}, resource_changes: [
  {address: "aws_vpc.old", mode: "managed", type: "aws_vpc", name: "old", change: {actions: ["delete"], before: {id: "vpc-0abcdef1234567890"}, after: null}},
  {address: "aws_vpc.new", mode: "managed", type: "aws_vpc", name: "new", change: {actions: ["create"], before: null, after: {}}}]}' > "$work/plan.json"
jq -n '{format_version: "1.0", terraform_version: "1.15.0", values: {}}' > "$work/shown-state.json"
cp -R "$work/old" "$work/same"
upgrade=(upgrade-review --old "$work/old" --detailed-exitcode)
check 0 '.result == "no_findings" and .planned == null and .inferred.findings == []' "${upgrade[@]}" --new "$work/same"
check 2 '.result == "findings" and [.planned.findings[] | [.code, .rule]] == [["planned-destroy", "still-imported"], ["planned-create", null]] and
  [.inferred.findings[].code] == ["changed-address"]' "${upgrade[@]}" --new "$work/new" --plan "$work/plan.json"
check 3 '.result == "incomplete" and [.incomplete_evidence[].code] == ["not-supplied"]' "${upgrade[@]}" --plan "$work/plan.json"
check 3 '.planned == null and [.incomplete_evidence[].code] == ["unreadable-plan"]' "${upgrade[@]}" --new "$work/same" --plan "$work/shown-state.json"
check 3 '[.incomplete_evidence[].code] == ["not-planned", "plan-mismatch"]' "${upgrade[@]}" --new "$work/same" --plan "$work/plan.json"
check 1 error "${upgrade[@]}" --new "$work/missing"
