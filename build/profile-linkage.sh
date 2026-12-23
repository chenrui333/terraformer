#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Diagnostic companion to check-profiles.sh. Never publish these unstripped links.
set -euo pipefail
name=${1:?profile name}
tags=${2:?build tags}
work=$(mktemp -d)
trap 'rm -f "$work/probe" "$work/deps"; rmdir "$work"' EXIT
export CGO_ENABLED=0 GOWORK=off LC_ALL=C

go build -mod=readonly -trimpath -buildvcs=false -tags="$tags" -ldflags='-w -dumpdep' \
  -o "$work/probe" . 2> "$work/deps" || { grep -v ' -> ' "$work/deps" >&2; exit 1; }
grep -q '^main.main -> ' "$work/deps"
# A marked caller appears on many graph edges. Count the function only once.
awk -v name="$name" '
  /<ReflectMethod>/ {
    for (i = 2; i <= NF; i++) {
      if ($i == "<ReflectMethod>" && !seen[$(i-1)]++) {
        if (++n <= 5) print name, "reflective lookup:", $(i-1)
      }
    }
  }
  END { print name, "reflection callers=" n+0 }
' "$work/deps"
# Report only attributed text. This excludes type data, relocation tables,
# package path strings and shared code outside the named package trees.
go tool nm -sort none -size "$work/probe" | awk -v name="$name" '
  $3 ~ /^[Tt]$/ {
    text += $2
    if ($4 ~ /^github\.com\/aws\/aws-sdk-go-v2\/service\//) {
      aws += $2
      if ($4 ~ /\.\(\*Client\)\.[A-Z][a-zA-Z0-9]+$/) {
        split($4, p, "/")
        split(p[5], s, ".")
        if (!(s[1] in clients)) count++
        clients[s[1]] = 1
        methods++
      }
    }
    if ($4 ~ /^k8s\.io\//) k8s += $2
    if ($4 ~ /^k8s\.io\/client-go\/kubernetes\/typed\//) {
      typed += $2
      if ($4 ~ /\.(Apply|Create|Delete|DeleteCollection|Patch|Update)$/) {
        mutators++
        mutatorText += $2
      }
    }
  }
  END {
    if (!text) exit 1
    printf "%s text_bytes=%d aws_sdk_service_text=%d aws_clients=%d aws_methods=%d k8s_text=%d typed_client_text=%d typed_mutators=%d typed_mutator_text=%d\n", name, text, aws, count, methods, k8s, typed, mutators, mutatorText
  }'
