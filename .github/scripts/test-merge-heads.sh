#!/usr/bin/env bash
# Merge pull request refs of a throwaway repository.
set -euo pipefail

script="$PWD/.github/scripts/merge-heads.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@localhost GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@localhost
export GITHUB_STEP_SUMMARY="$work/summary"

git init --quiet -b base "$work/origin"
cd "$work/origin"
echo base > shared
git add shared
git commit --quiet -m base
pull() { # NUMBER FILE CONTENT
  git checkout --quiet -B "pr$1" base
  echo "$3" > "$2"
  git add "$2"
  git commit --quiet -m "change $1"
  git update-ref "refs/pull/$1/head" HEAD
}
pull 1 one one
pull 2 two two
pull 3 shared left
pull 4 shared right
git checkout --quiet base
sha() { git -C "$work/origin" rev-parse "refs/pull/$1/head"; }

run() {
  rm -rf "$work/clone" "$work/summary"
  git clone --quiet "$work/origin" "$work/clone"
  (cd "$work/clone" && bash "$script" "$@") > "$work/log" 2>&1
}
rejects() { # TEXT HEADS
  if run "$2"; then echo "accepted '$2'" >&2; exit 1; fi
  grep -Fq "$1" "$work/log" || { cat "$work/log" >&2; exit 1; }
}

first="$(sha 1)" second="$(sha 2)" third="$(sha 3)" fourth="$(sha 4)"
run "1:${first:0:12} 2:$second"
[[ -f "$work/clone/one" && -f "$work/clone/two" ]]
grep -Fq -- "- #1 at $first" "$work/summary"
grep -Fq -- "- #2 at $second" "$work/summary"

# A push after the review must not slip in.
rejects 'is now at' "1:${second:0:12}"
rejects 'does not merge' "3:${third:0:12} 4:${fourth:0:12}"
rejects 'shared' "3:${third:0:12} 4:${fourth:0:12}"
rejects 'is not PR:SHA' "1:${first:0:7}"
rejects 'is not PR:SHA' "--upload-pack=x"
rejects 'at least one' ''
echo 'merge-heads checks passed'
