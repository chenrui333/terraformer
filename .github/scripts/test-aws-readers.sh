#!/usr/bin/env bash
set -euo pipefail

sdk='github.com/aws/aws-sdk-go-v2/service'
provider='github.com/chenrui333/terraformer/providers/aws'
clients="  123 T $sdk/ec2.(*Client).DescribeInstances
  456 T $sdk/quicksight.(*Client).ListFolders
  789 T $sdk/sagemaker.(*Client).ListModels"
readers="  1234 T $provider.(*ec2SDKReader).DescribeInstances
  4567 T $provider.(*quicksightSDKReader).ListFolders
  7890 T $provider.(*sagemakerSDKReader).ListModels"
reads="$clients
$readers"
check() { awk -f .github/scripts/check-aws-readers.awk; }
check <<< "$reads"
assert_rejected() {
  local message
  if message=$(check <<< "$1" 2>&1); then
    echo "unexpectedly accepted $2" >&2
    exit 1
  fi
  [[ "$message" == *"$2"* ]]
}
assert_rejected '' 'Missing AWS read symbol'
assert_rejected "$clients" 'Missing AWS SDKReader symbol'
for name in ec2.DescribeInstances quicksight.ListFolders sagemaker.ListModels; do
  op=${name#*.}
  assert_rejected "$(grep -vF ".$op" <<< "$clients")
$readers" "Missing AWS read symbol: $name"
  assert_rejected "$clients
$(grep -vF ".$op" <<< "$readers")" "Missing AWS SDKReader symbol: $name"
done
assert_rejected "$reads
  abc T $sdk/ec2.(*Client).TerminateInstances" 'TerminateInstances'
# nm is unsorted: a leaked client method can precede its reader.
assert_rejected "$reads
  def T $sdk/rds.(*Client).CreateDBCluster
  012 T $provider.(*rdsSDKReader).DescribeDBClusters" 'CreateDBCluster'

reflection() { awk -f .github/scripts/check-reflection.awk; }
graph='main.main -> example.com/sdk.New
example.com/sdk.New -> fmt.Sprint'
reflection <<< "$graph"
for input in "$graph
example.com/sdk.New -> example.com/sdk.lookup <ReflectMethod>" 'main.go:3:2: undefined: missing' ''; do
  if message=$(reflection <<< "$input" 2>&1); then
    echo "unexpectedly accepted linker output: $input" >&2
    exit 1
  fi
  case "$input" in
    *Reflect*) [[ "$message" == *'lookup: example.com/sdk.lookup'* ]] ;;
    *) [[ "$message" == *"$input"*'did not print its reachability graph'* ]] ;;
  esac
done

# Splitting out the root link must still compile unreferenced libraries and
# fixture mains. A go build -o <directory> shortcut would miss the former.
build="$PWD/.github/scripts/build-full.sh"
fixture="$(mktemp -d)"
trap 'rm -rf "$fixture"' EXIT
cd "$fixture"
export RUNNER_OS=Linux GOWORK=off CGO_ENABLED=0
printf 'module example.com/probe\n\ngo 1.23\n' > go.mod
printf 'package main\nfunc main() {}\n' > main.go
mkdir library fixture testonly
printf 'package testonly\n' > testonly/probe_test.go
printf 'package library\nvar _ = missingLibraryValue\n' > library/unused.go
printf 'package main\nfunc main() { missingFixtureCall() }\n' > fixture/main.go
if bash "$build" > log 2>&1; then
  echo 'unexpectedly accepted broken non-root packages' >&2
  exit 1
fi
grep -Fq 'undefined: missingLibraryValue' log
grep -Fq 'undefined: missingFixtureCall' log
if grep -Fq 'no non-test Go files' log; then
  cat log >&2
  exit 1
fi
