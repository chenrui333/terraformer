#!/usr/bin/env bash
set -euo pipefail

fixture="$(mktemp -d)"
trap 'rm -rf "$fixture"' EXIT
export GITHUB_STEP_SUMMARY="$fixture/summary"
gate() { bash .github/scripts/lint-gate.sh "$fixture/report" > "$fixture/log" 2>&1; }
assert_rejected() {
  if gate; then
    echo "unexpectedly accepted $1" >&2
    exit 1
  fi
}

echo '{"Issues":[]}' > "$fixture/report"
gate

# golangci-lint's report after deleting only the call to helper.
echo '{"Issues":[{"FromLinter":"unused","Text":"func helper is unused","Severity":"",
  "Pos":{"Filename":"main.go","Offset":19,"Line":3,"Column":6}}]}' > "$fixture/report"
assert_rejected 'an unused symbol'
grep -Fxq 'main.go:3:6: func helper is unused (unused)' "$fixture/log"
grep -Fxq 'main.go:3:6: func helper is unused (unused)' "$fixture/summary"

for report in '' '{}' '{"Issues":null}' '{"Issues":['; do
  printf '%s' "$report" > "$fixture/report"
  assert_rejected "incomplete report '$report'"
done
rm "$fixture/report"
assert_rejected 'a missing report'
