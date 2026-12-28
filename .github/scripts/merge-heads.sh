#!/usr/bin/env bash
# Merge exact pull request heads into the checked out integration branch, so
# that one job can test them together. Nothing is pushed.
# Usage: merge-heads.sh 'PR:SHA PR:SHA ...' (at least 12 digits of each SHA)
set -euo pipefail

fail() {
  echo "::error::$1" >&2
  exit 1
}

read -ra heads <<< "${1:-}"
[[ "${#heads[@]}" -gt 0 ]] || fail 'Name at least one pull request as PR:SHA.'
export GIT_AUTHOR_NAME=integration GIT_AUTHOR_EMAIL=integration@localhost
export GIT_COMMITTER_NAME=integration GIT_COMMITTER_EMAIL=integration@localhost
echo "Base: $(git rev-parse HEAD)" | tee -a "${GITHUB_STEP_SUMMARY:-/dev/null}"
for item in "${heads[@]}"; do
  [[ "$item" =~ ^([0-9]+):([0-9a-f]{12,40})$ ]] || fail "'$item' is not PR:SHA."
  number="${BASH_REMATCH[1]}" want="${BASH_REMATCH[2]}"
  git fetch --quiet origin "refs/pull/$number/head"
  head="$(git rev-parse FETCH_HEAD)"
  [[ "$head" == "$want"* ]] || fail "#$number is now at $head, not at $want. Start again with the current heads."
  if ! git merge --quiet --no-ff -m "Merge #$number at $head" "$head"; then
    fail "#$number does not merge with the pull requests before it: $(git diff --name-only --diff-filter=U | tr '\n' ' ')"
  fi
  echo "- #$number at $head" | tee -a "${GITHUB_STEP_SUMMARY:-/dev/null}"
done
