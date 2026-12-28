#!/usr/bin/env bash
set -euo pipefail

case "${1:-}" in
  aws) tags=tfm_select,tfm_aws,disable_grpc_modules,grpcnotrace,validator_novalidatefn ;;
  all) tags=disable_grpc_modules,grpcnotrace,validator_novalidatefn ;;
  *) echo 'usage: check-aws-readers.sh aws|all [release]' >&2; exit 2 ;;
esac

# The compiler flags of a release can change what the linker keeps, but only the
# release job has objects compiled with them.
flags=()
case "${2:-}" in
  '') ;;
  release) read -ra flags < build/internal/selection/release-flags ;;
  *) echo "unknown profile: $2" >&2; exit 2 ;;
esac

# Test the shipped pure-Go profile. Omit DWARF but retain the symbol table
# for nm; never publish this probe.
output="$(mktemp -d)"
trap 'rm -rf "$output"' EXIT
CGO_ENABLED=0 go build -tags="$tags" ${flags[@]+"${flags[@]}"} -ldflags='-w -dumpdep' -o "$output/terraformer" . 2>&1 |
  LC_ALL=C awk -f .github/scripts/check-reflection.awk
go tool nm -sort none "$output/terraformer" | LC_ALL=C awk -f .github/scripts/check-aws-readers.awk
