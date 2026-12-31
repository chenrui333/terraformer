#!/usr/bin/env bash
# Catch growth of the single-provider binaries before a release snapshot does.
# DigitalOcean is close to their median. No cache has objects with ReleaseFlags,
# and compiling them here would take longer than all other steps. So this build
# is larger than the published one: 23.18 instead of 22.54 MiB, and 84.16 instead
# of 80.36 MiB for AWS (commit 4c4a3c004, snapshot 52242921872). The published
# Windows binary has 0.72 MiB more than Linux and may have 24 MiB, which is 23.9
# here. The limits below stop earlier. They do not replace the release limits.
set -euo pipefail
output="$(mktemp -d)"
trap 'rm -rf "$output"' EXIT
tags=tfm_select,disable_grpc_modules,grpcnotrace,validator_novalidatefn
status=0
for entry in digitalocean:23.8 aws:87; do
  provider=${entry%:*} limit=${entry#*:}
  GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -tags="$tags,tfm_$provider" -ldflags='-s -w' -o "$output/terraformer" .
  size=$(wc -c < "$output/terraformer")
  awk -v name="$provider" -v size="$size" -v limit="$limit" 'BEGIN {
    printf "terraformer-%s linux/amd64: %.2f MiB, limit %s MiB\n", name, size / 1048576, limit
    exit size > limit * 1048576
  }' || status=1
done
exit "$status"
