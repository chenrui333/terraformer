#!/usr/bin/env bash
# Only files that the job cannot have used may go.
set -euo pipefail

GOCACHE="$(mktemp -d)"
export GOCACHE
trap 'rm -rf "$GOCACHE"' EXIT
now="$(date +%s)"
mkdir "$GOCACHE/0a"
age() { python3 -c 'import os,sys; open(sys.argv[1], "a").close(); os.utime(sys.argv[1], (float(sys.argv[2]),) * 2)' "$GOCACHE/$1" "$2"; }
start=$((now - 30 * 60))
age 0a/used-a "$((now - 60))"
age 0a/saved-within-the-hour-d "$((start - 50 * 60))"
age 0a/old-a "$((start - 2 * 3600))"
age 0a/old-d "$((start - 48 * 3600))"
age README "$((start - 48 * 3600))"
bash .github/scripts/trim-go-cache.sh "$start"
left="$(cd "$GOCACHE" && find . -type f | sort | tr '\n' ' ')"
[[ "$left" == './0a/saved-within-the-hour-d ./0a/used-a ./README ' ]] || { echo "unexpected files left: $left" >&2; exit 1; }
if bash .github/scripts/trim-go-cache.sh '' 2>/dev/null; then echo 'accepted an empty start time' >&2; exit 1; fi
echo 'trim-go-cache checks passed'
