#!/usr/bin/env bash
set -euo pipefail

case "${1:-}" in
  aws) tags=tfm_select,tfm_aws,disable_grpc_modules ;;
  all) tags=disable_grpc_modules ;;
  *) echo 'usage: check-aws-readers.sh aws|all' >&2; exit 2 ;;
esac

# Kustomize brings in plugin. With cgo the linker keeps exported methods
# for dynamic loading, so only the shipped pure-Go profiles test pruning.
# Omit DWARF but retain the symbol table for nm; never publish this probe.
output="$(mktemp -d)"
trap 'rm -rf "$output"' EXIT
CGO_ENABLED=0 go build -tags="$tags" -ldflags=-w -o "$output/terraformer" .
go tool nm -sort none "$output/terraformer" | LC_ALL=C awk -f .github/scripts/check-aws-readers.awk
