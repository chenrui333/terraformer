#!/usr/bin/env bash
# Delete compiled packages that this job did not use, before it saves GOCACHE.
# A restored cache still has the packages of older dependency versions. Without
# this, the saved copy grows with every update.
# Go sets the time of a cache file on use, but at most once per hour. So a file
# is unused only if it is more than an hour older than the start of the job.
# Usage: trim-go-cache.sh JOB_START_IN_EPOCH_SECONDS
set -euo pipefail

[[ $# == 1 && "$1" =~ ^[0-9]+$ ]] || { echo 'usage: trim-go-cache.sh JOB_START_IN_EPOCH_SECONDS' >&2; exit 2; }
minutes=$((($(date +%s) - $1) / 60 + 62))
size() { du -sk "$GOCACHE" | cut -f1; }
before="$(size)"
find "$GOCACHE" -type f \( -name '*-a' -o -name '*-d' \) -mmin "+$minutes" -delete
echo "GOCACHE: $((before / 1024)) MiB before, $(($(size) / 1024)) MiB after dropping unused packages"
