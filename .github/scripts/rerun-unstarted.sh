#!/usr/bin/env bash
# Re-run only the jobs that GitHub cancelled because no runner picked them up.
# Jobs that ran and failed, or that a person or a newer run cancelled, stay as they are.
# Usage: rerun-unstarted.sh [--dry-run] RUN_ID
set -euo pipefail

dry_run=false
if [[ "${1:-}" == --dry-run ]]; then
  dry_run=true
  shift
fi
[[ $# == 1 && "$1" =~ ^[0-9]+$ ]] || { echo 'usage: rerun-unstarted.sh [--dry-run] RUN_ID' >&2; exit 2; }
run=$1
repo="${GH_REPO:-chenrui333/terraformer}"

# Every unsuccessful job of the latest attempt. Only a job without steps can be unstarted.
rows="$(gh api --paginate "repos/$repo/actions/runs/$run/jobs?filter=latest&per_page=100" | jq -r '
  .jobs[] | select(.conclusion | IN("success", "skipped", "neutral", null) | not) |
  [.id, (.conclusion == "cancelled" and (.steps | length) == 0), .name] | @tsv')"

jobs=()
others=0
while IFS=$'\t' read -r id candidate name; do
  [[ -n "$id" ]] || continue
  if [[ "$candidate" == true ]] &&
     gh api "repos/$repo/check-runs/$id/annotations" | jq -e 'any(.[]; .message | contains("not acquired by Runner"))' >/dev/null; then
    jobs+=("$id")
    echo "Never started: $name ($id)"
  else
    others=$((others + 1))
  fi
done <<<"$rows"

if [[ "${#jobs[@]}" == 0 ]]; then
  echo "No job in run $run is waiting for a runner that never came. $others other job(s) did not succeed."
  exit 0
fi

# GitHub re-runs either one job or all unsuccessful jobs in an attempt.
if [[ "${#jobs[@]}" == 1 || "$others" != 0 ]]; then
  args=(--job "${jobs[0]}")
else
  args=(--failed)
fi
if [[ "$dry_run" == true ]]; then
  echo "Would run: gh run rerun $run -R $repo ${args[*]}"
else
  gh run rerun "$run" -R "$repo" "${args[@]}"
fi
if [[ "${#jobs[@]}" -gt 1 && "$others" != 0 ]]; then
  echo "$others job(s) failed for another reason, so only the first unstarted job can restart now."
  echo "Run this again when the new attempt ends."
fi
