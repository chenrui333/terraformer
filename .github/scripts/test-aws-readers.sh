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
