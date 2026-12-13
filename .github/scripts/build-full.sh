#!/usr/bin/env bash
set -euo pipefail

if [[ "$RUNNER_OS" != Linux ]]; then
  exec go build -v -ldflags='-s -w' ./...
fi

# Link the root CLI once, retaining its symbols for the Linux reader check.
# Keep every other ./... package, including standalone libraries and fixture
# mains. A single `go build -o directory` would skip non-main packages.
# `go build ./...` skips test-only directories; explicit import paths fail
# for them. Use the same pure-Go file selection as the rest of this job.
packages="$(go list -f '{{if and .GoFiles (ne .ImportPath .Module.Path)}}{{.ImportPath}}{{end}}' ./...)"
others=()
while IFS= read -r package; do
  others+=("$package")
done <<< "$packages"
go build -v -ldflags='-s -w' "${others[@]}"
bash .github/scripts/check-aws-readers.sh all
