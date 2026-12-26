#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Compare the same native, local-only provider selection on both revisions.
set -euo pipefail
export CGO_ENABLED=0 GOWORK=off GOFLAGS=-p=2 LC_ALL=C
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tags=tfm_select,disable_grpc_modules,grpcnotrace,validator_novalidatefn,tfm_kubernetes,tfm_helm,tfm_local
flags=(-mod=readonly -trimpath -buildvcs=false -tags="$tags")

measure() {
  local label=$1
  go build "${flags[@]}" -ldflags='-s -w' -o "$work/cluster" .
  printf '%s cluster bytes=%d\n' "$label" "$(wc -c < "$work/cluster")"
  # Keep the symbol table only for the probe, never in the installed size.
  go build "${flags[@]}" -ldflags='-w -dumpdep' -o "$work/probe" . 2> "$work/deps" ||
    { grep -v ' -> ' "$work/deps" >&2; exit 1; }
  grep -q '^main.main -> ' "$work/deps"
  go tool nm -sort none -size "$work/probe" | awk -v label="$label" '
    $3 ~ /^[Tt]$/ && $4 ~ /^k8s\.io\/client-go\/kubernetes\/typed\// {
      text += $2
      if ($4 ~ /\.(Apply|Create|Delete|DeleteCollection|Patch|Update)$/) writes++
    }
    END {
      printf "%s typed_client_text=%d typed_mutators=%d\n", label, text, writes
      if (!text || (label == "current" && writes)) exit 1
    }'
  if [[ "$label" == current ]] && grep -m 5 '<ReflectMethod>' "$work/deps"; then
    echo 'Reflective method lookup disables pruning in the cluster profile' >&2
    exit 1
  fi
}

go version
if [[ ${1:-} == --compare ]]; then
  mkdir "$work/base"
  git archive 054c8b749588f648b823fc5b30071c809344653a | tar -x -C "$work/base"
  (cd "$work/base" && measure v0.16.0)
fi
measure current
