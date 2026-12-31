#!/usr/bin/env bash
# Compare branches of a throwaway repository with its main.
set -euo pipefail

script="$PWD/.github/scripts/same-as-main.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@localhost GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@localhost
export GITHUB_OUTPUT="$work/output" GITHUB_STEP_SUMMARY="$work/summary"

git init --quiet -b main "$work/origin"
cd "$work/origin"
echo one > file
git add file
git commit --quiet -m one
git checkout --quiet -b linked
git commit --quiet --allow-empty -m 'connect the history'
git checkout --quiet -b changed
echo two > file
git commit --quiet -am two
git checkout --quiet main

check() { # BRANCH WANT
  rm -rf "$work/clone" "$GITHUB_OUTPUT"
  touch "$GITHUB_OUTPUT"
  git clone --quiet --depth=1 --branch "$1" "file://$work/origin" "$work/clone"
  (cd "$work/clone" && bash "$script" > /dev/null)
  [[ "$(cat "$GITHUB_OUTPUT")" == "$2" ]] || { echo "$1: got '$(cat "$GITHUB_OUTPUT")', want '$2'" >&2; exit 1; }
}
check linked 'same=true'
check changed ''
grep -Fq "main at $(git rev-parse main)" "$GITHUB_STEP_SUMMARY"
echo 'same-as-main checks passed'
