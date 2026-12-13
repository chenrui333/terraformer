#!/usr/bin/env bash
set -euo pipefail

fixture="$(mktemp -d)"
trap 'rm -rf "$fixture"' EXIT
export RUNNER_TEMP="$fixture" GITHUB_STEP_SUMMARY="$fixture/summary"
RUNNER_OS="$(uname -s)"
RUNNER_ARCH="$(uname -m)"
export RUNNER_OS RUNNER_ARCH GO_VERSION=fixture BUILD_CACHE=exact GITHUB_SHA=first
measure() { python3 .github/scripts/build-metrics.py "$@"; }

# Exercise the host's real ru_maxrss units and child accounting, not just
# the wrapper's own resident set. A 1024x unit error fails either bound.
measure build bash -c 'python3 -c "a = b\"x\" * (32 * 1024 * 1024)"; true'
cat > "$fixture/benchmarks.txt" <<'EOF'
pkg: first
cpu: sample
BenchmarkJoin/large-2 10 100 ns/op 300 B/op 1 allocs/op
BenchmarkJoin/large-2 10 10 ns/op 200 B/op 3 allocs/op
BenchmarkJoin/large-2 10 20 ns/op 400 B/op 2 allocs/op
pkg: second
cpu: sample
BenchmarkJoin/large-2 10 50 ns/op 100 B/op 0 allocs/op
EOF
measure report
jq -e '.phases[0].peak_rss_bytes > 30000000 and .phases[0].peak_rss_bytes < 1000000000 and
  .benchmarks["first/BenchmarkJoin/large-2"] == {"ns/op":20,"B/op":300,"allocs/op":2} and
  .benchmarks["second/BenchmarkJoin/large-2"]["ns/op"] == 50' "$fixture/metrics.json"

# An RSS regression is advisory, and timing deltas across different CPUs or
# cache states must not be presented as comparable.
printf '%s\n' '{"phase":"build","seconds":10,"status":0,"peak_rss_bytes":1200000000}' > "$fixture/build-phases.jsonl"
sed 's/cpu: sample/cpu: other/;s/20 ns/40 ns/' "$fixture/benchmarks.txt" > "$fixture/new"
mv "$fixture/new" "$fixture/benchmarks.txt"
GITHUB_SHA=second measure report > "$fixture/log"
grep -Fq '::warning::build peak RSS increased' "$fixture/log"
grep -Fq 'first/BenchmarkJoin/large-2` | 40.0 |' "$fixture/summary"
report_rss() {
  printf '{"phase":"build","seconds":20,"status":0,"peak_rss_bytes":%d}\n' "$1" > "$fixture/build-phases.jsonl"
  measure report > "$fixture/log"
}

# More than 10%, but exactly 128 MiB. The absolute bound must be exceeded.
report_rss $((1200000000 + 128 * 1024 * 1024))
[[ ! -s "$fixture/log" ]]

BUILD_CACHE=cold report_rss 2000000000
[[ ! -s "$fixture/log" ]]
grep -Fq '| build | 0 | 20.000 | 1907.3 |' "$fixture/summary"

# More than 128 MiB, but exactly 10% on the same cold-cache baseline.
BUILD_CACHE=cold report_rss 2200000000
[[ ! -s "$fixture/log" ]]

status=0
measure test bash -c 'exit 37' || status=$?
[[ "$status" == 37 ]]
measure report
jq -e '.phases[-1].status == 37' "$fixture/metrics.json"
