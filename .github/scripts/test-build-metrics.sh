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

# Exercise the blocking medians separately from the advisory cache comparison.
budget_samples() {
  local i
  for i in 1 2 3 4 5; do
    cat <<EOF
pkg: github.com/chenrui333/terraformer/terraformutils
BenchmarkConnectServices/parent/400x400-2 10 1 ns/op 63768 B/op 1208 allocs/op
BenchmarkConnectServices/blocks.refs/400x400-2 10 1 ns/op 50984 B/op 408 allocs/op
BenchmarkFilterCleanup/2000-2 10 1 ns/op 262304 B/op 9 allocs/op
pkg: github.com/chenrui333/terraformer/providers/aws
BenchmarkSecurityGroupDenseCycleDetection-2 10 1 ns/op 63000 B/op 786 allocs/op
pkg: github.com/chenrui333/terraformer/cmd
EOF
    if [[ "$i" -le 2 ]]; then
      echo 'BenchmarkReplayPublication-2 10 1 ns/op 9999999 B/op 99999 allocs/op'
    else
      echo "BenchmarkReplayPublication-2 10 999999999 ns/op $1 B/op $2 allocs/op"
    fi
  done > "$fixture/benchmarks.txt"
}
assert_budget_failure() {
  if measure check-allocations > "$fixture/log" 2>&1; then
    echo "unexpectedly accepted $1" >&2
    exit 1
  fi
  grep -Fq "$1" "$fixture/log"
}
budget_samples 600000 5800
measure check-allocations
budget_samples 600001 5800
assert_budget_failure 'B/op exceeds'
budget_samples 600000 5801
assert_budget_failure 'allocs/op exceeds'
sed '$d' "$fixture/benchmarks.txt" > "$fixture/new"
mv "$fixture/new" "$fixture/benchmarks.txt"
assert_budget_failure 'expected five valid'

# The pull request check runs only the budgeted fixtures and fails with them.
budget_samples 600000 5800
mkdir "$fixture/bin"
cat > "$fixture/bin/go" <<EOF2
#!/usr/bin/env bash
printf '%s\n' "\$*" > "$fixture/args"
cat "$fixture/samples"
exit "\$(cat "$fixture/status")"
EOF2
chmod +x "$fixture/bin/go"
mv "$fixture/benchmarks.txt" "$fixture/samples"
echo 0 > "$fixture/status"
PATH="$fixture/bin:$PATH" measure allocations
for name in ConnectServices FilterCleanup ReplayPublication SecurityGroupDenseCycleDetection; do
  grep -Fq "Benchmark$name" "$fixture/args"
done
if grep -Fq PrintTfState "$fixture/args"; then exit 1; fi
echo 1 > "$fixture/status"
if PATH="$fixture/bin:$PATH" measure allocations > "$fixture/log" 2>&1; then
  echo 'unexpectedly accepted a failed benchmark run' >&2
  exit 1
fi
# The log is the only place that shows why.
grep -Fq BenchmarkFilterCleanup "$fixture/log"

# A package list without a final newline must not lose its last package.
mkdir -p "$fixture/.github/scripts"
printf './first\n./last' > "$fixture/.github/scripts/pr-core-packages.txt"
echo 0 > "$fixture/status"
core_test="$PWD/.github/scripts/pr-core-test.sh"
mkdir -p "$fixture/tests/isolation"
cp tests/isolation/go-test.sh "$fixture/tests/isolation/"
(cd "$fixture" && PATH="$fixture/bin:$PATH" bash "$core_test" > "$fixture/log")
grep -Fxq "test -exec '$(cd "$fixture" && pwd)/tests/isolation/run.py' --native -- ./first ./last -count=1" "$fixture/args"
