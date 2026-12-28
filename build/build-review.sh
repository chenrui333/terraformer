#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Build the SDK-free review binary for GOOS/GOARCH (default: this machine).
# Run from the repository root. TERRAFORMER_LDFLAGS replaces the linker flags.
set -euo pipefail
export CGO_ENABLED=0 GOWORK=off
output=${1:?usage: bash build/build-review.sh OUTPUT_FILE}
packages=$(go list -mod=readonly -deps ./cmd/review)
# Reject discovery, plugin clients, cloud SDKs, HTTP and publication before linking.
if grep -E '^(github\.com/chenrui333/terraformer/(cmd$|providers/|terraformutils(/|$))|github\.com/(aws/|awsdocs/|Azure/|GoogleCloudPlatform/|hashicorp/(hcl|terraform|go-plugin|go-getter)|opentofu/)|cloud\.google\.com/|google\.golang\.org/(api|grpc)/|k8s\.io/|net/http(/|$)|os/exec$)' <<< "$packages"; then
  echo 'unexpected review dependency' >&2
  exit 1
fi
go build -mod=readonly -trimpath -buildvcs=false -ldflags="${TERRAFORMER_LDFLAGS:--s -w}" -o "$output" ./cmd/review
# The flag library imports net for its address types. The function table, which
# -s keeps, must show that nothing can connect, resolve names or start a process.
if LC_ALL=C grep -aoE 'net\.\(\*(Dialer|Resolver|ListenConfig)\)\.[A-Za-z]+|syscall\.[cC]onnect|os\.StartProcess' "$output"; then
  rm -f "$output"
  echo 'unexpected network or process code in the review binary' >&2
  exit 1
fi
printf 'review packages=%s bytes=%s\n' "$(wc -l <<< "$packages" | tr -d ' ')" "$(wc -c < "$output" | tr -d ' ')"
