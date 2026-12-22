#!/usr/bin/env bash
# Fail on every issue in a golangci-lint JSON report, wherever it is. Removing
# a caller makes a symbol unused on a line the pull request never touched.
set -euo pipefail

# An absent, empty or incomplete report is an error, not a clean run.
count="$(jq -e '.Issues | arrays | length' "$1")"
[[ "$count" == 0 ]] && exit 0

issues="$(jq -r '.Issues[] | "\(.Pos.Filename):\(.Pos.Line):\(.Pos.Column): " +
  (.Text | gsub("\\s+"; " ")) + " (\(.FromLinter))"' "$1")"
{
  echo "golangci-lint found $count issue(s), including lines outside the diff:"
  echo '```'
  echo "$issues"
  echo '```'
} | tee -a "$GITHUB_STEP_SUMMARY"
exit 1
