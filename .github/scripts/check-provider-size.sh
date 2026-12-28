#!/usr/bin/env bash
# Catch growth of the single-provider binaries before a release snapshot does.
# DigitalOcean is close to their median. Its Windows binary is 0.70 MiB larger
# and may have 24 MiB, so stop here at 23.3 MiB. AWS has its release limit.
# Published binaries are smaller: see ReleaseFlags. No cache has objects with
# those flags, and compiling them here would take longer than all other steps.
set -euo pipefail
output="$(mktemp -d)"
trap 'rm -rf "$output"' EXIT
tags=tfm_select,disable_grpc_modules,grpcnotrace,validator_novalidatefn
status=0
for entry in digitalocean:23.3 aws:85; do
  provider=${entry%:*} limit=${entry#*:}
  GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -tags="$tags,tfm_$provider" -ldflags='-s -w' -o "$output/terraformer" .
  size=$(wc -c < "$output/terraformer")
  awk -v name="$provider" -v size="$size" -v limit="$limit" 'BEGIN {
    printf "terraformer-%s linux/amd64: %.2f MiB, limit %s MiB\n", name, size / 1048576, limit
    exit size > limit * 1048576
  }' || status=1
done
exit "$status"
