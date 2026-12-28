#!/usr/bin/env bash
set -euo pipefail

# Keep every ./... package, including standalone libraries and fixture mains.
# A single `go build -o directory` would skip non-main packages.
# `go build ./...` skips test-only directories; explicit import paths fail
# for them. Use the same pure-Go file selection as the rest of this job.
packages="$(go list -f '{{if .GoFiles}}{{.ImportPath}}{{end}}' ./...)"
root=github.com/chenrui333/terraformer
others=()
while IFS= read -r package; do
  case "$package" in
    # Linux links the root CLI once below, with its symbols for the reader check.
    "$root") [[ "$RUNNER_OS" == Linux ]] || others+=("$package") ;;
    # Programs under tests/ need a live account and are never shipped. Linux
    # links them. On macOS each link takes about two minutes and finds nothing
    # that the link of the root CLI does not; go vet still type-checks them.
    "$root"/tests/*) [[ "$RUNNER_OS" != Linux ]] || others+=("$package") ;;
    *) others+=("$package") ;;
  esac
done <<< "$packages"
go build -v -ldflags='-s -w' "${others[@]}"
if [[ "$RUNNER_OS" == Linux ]]; then
  bash .github/scripts/check-aws-readers.sh all
fi
