#!/usr/bin/env bash
set -euo pipefail

case "${1:-}" in
  aws) tags=tfm_select,tfm_aws,disable_grpc_modules,grpcnotrace ;;
  all) tags=disable_grpc_modules,grpcnotrace ;;
  *) echo 'usage: check-aws-readers.sh aws|all' >&2; exit 2 ;;
esac

# Kustomize brings in plugin. With cgo the linker keeps exported methods
# for dynamic loading, so only the shipped pure-Go profiles test pruning.
# Omit DWARF but retain the symbol table for nm; never publish this probe.
output="$(mktemp -d)"
trap 'rm -rf "$output"' EXIT
if [[ "$1" == aws ]]; then
  # One reachable reflect.Method or MethodByName call with an unknown name
  # makes the linker keep every exported method of every reachable type.
  # It marks such callers. A new dependency can reintroduce one at any depth.
  CGO_ENABLED=0 go build -tags="$tags" -ldflags='-w -dumpdep' -o "$output/terraformer" . 2> "$output/deps" ||
    { grep -v ' -> ' "$output/deps" >&2; exit 1; }
  grep -q '^main.main -> ' "$output/deps" # Prove the graph was captured.
  if grep -m 5 '<ReflectMethod>' "$output/deps" >&2; then
    echo 'Reflective method lookup disables method pruning; see "Method pruning" in docs/ci-build-performance.md' >&2
    exit 1
  fi
else
  CGO_ENABLED=0 go build -tags="$tags" -ldflags=-w -o "$output/terraformer" .
fi
go tool nm -sort none "$output/terraformer" | LC_ALL=C awk -f .github/scripts/check-aws-readers.awk
