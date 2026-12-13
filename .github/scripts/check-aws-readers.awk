# SPDX-License-Identifier: Apache-2.0
# Input: go tool nm -sort none on a pure-Go CLI with its symbol table.
# Require known reads so an empty, stripped or wrong binary cannot pass.
BEGIN {
  required["ec2.DescribeInstances"] = 1
  required["quicksight.ListFolders"] = 1
  required["sagemaker.ListModels"] = 1
  for (name in required) {
    split(name, parts, ".")
    protected[parts[1]] = 1
    readers[name] = 1
  }
}
$2 ~ /^[Tt]$/ && $3 ~ /^github\.com\/chenrui333\/terraformer\/providers\/aws\.\(\*[a-z0-9]+SDKReader\)\.[A-Z][a-zA-Z0-9]+$/ {
  name = $3
  sub(/^.*\(\*/, "", name)
  sub(/SDKReader\)/, "", name)
  split(name, parts, ".")
  protected[parts[1]] = 1
  delete readers[name]
}
$2 ~ /^[Tt]$/ && $3 ~ /^github\.com\/aws\/aws-sdk-go-v2\/service\/[a-z0-9]+\.\(\*Client\)\.[A-Z][a-zA-Z0-9]+$/ {
  split($3, parts, "/")
  split(parts[5], method, ".")
  service = method[1]
  op = method[3]
  delete required[service "." op]
  # One raw client escaping through a paginator retains its entire method set.
  if (op ~ /^(Create|Delete|Update|Put|Terminate|RunInstances)/) {
    if (!writes[service]) example[service] = op
    writes[service]++
  }
}
END {
  for (name in required) {
    print "Missing AWS read symbol: " name > "/dev/stderr"
    failed = 1
  }
  for (name in readers) {
    print "Missing AWS SDKReader symbol: " name > "/dev/stderr"
    failed = 1
  }
  for (service in protected) {
    if (writes[service]) {
      print service ": linked " writes[service] " unexpected SDK operations including " example[service] "; check for raw *Client interface conversions" > "/dev/stderr"
      failed = 1
    }
  }
  exit failed
}
