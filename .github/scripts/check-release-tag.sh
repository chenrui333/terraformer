#!/usr/bin/env bash
# Accept only a vMAJOR.MINOR.PATCH tag whose commit is on main.
# Needs a full checkout with tags and origin/main.
set -euo pipefail

tag="${1:-}"
fail() {
  echo "::error::$1" >&2
  exit 1
}

number='(0|[1-9][0-9]*)'
[[ "$tag" =~ ^v$number\.$number\.$number$ ]] || fail 'A release tag must look like vMAJOR.MINOR.PATCH.'
commit="$(git rev-parse --verify --quiet "refs/tags/$tag^{commit}")" || fail "Tag $tag does not exist."
git merge-base --is-ancestor "$commit" refs/remotes/origin/main || fail "The commit of tag $tag is not on main."
echo "$tag is $commit, on main."
