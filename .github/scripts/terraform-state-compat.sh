#!/usr/bin/env bash

set -euo pipefail

# Keep this default list aligned with Terraform minor lines supported by generated state.
minors=${TERRAFORM_COMPAT_MINORS:-"1.9 1.10 1.11 1.12 1.13 1.14"}
work_dir=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/terraformer-state-compat.XXXXXXXX")
mkdir -p "$work_dir/bin" "$work_dir/downloads"
trap 'rm -rf "$work_dir"' EXIT

case "$(uname -s | tr '[:upper:]' '[:lower:]')" in
  darwin) os=darwin ;;
  linux) os=linux ;;
  *) echo "unsupported os: $(uname -s)" >&2; exit 1 ;;
esac

case "$(uname -m)" in
  arm64|aarch64) arch=arm64 ;;
  x86_64) arch=amd64 ;;
  *) echo "unsupported arch: $(uname -m)" >&2; exit 1 ;;
esac

verify_download() {
  local digest=$1 archive=$2
  [[ "$digest" =~ ^[0-9a-f]{64}$ ]] || { echo "missing checksum for $archive" >&2; return 1; }
  if command -v sha256sum >/dev/null; then
    printf '%s  %s\n' "$digest" "$archive" | sha256sum -c -
  else
    printf '%s  %s\n' "$digest" "$archive" | shasum -a 256 -c -
  fi
}

index_path="$work_dir/terraform-index.json"
curl -fsSL --retry 3 https://releases.hashicorp.com/terraform/index.json -o "$index_path"

for minor in $minors; do
  version=$(
    jq -r --arg prefix "$minor." '
      .versions
      | keys[]
      | select(startswith($prefix))
      | select(test("^([0-9]+\\.){2}[0-9]+$"))
      | . as $version
      | split(".") as $parts
      | [$parts[2] | tonumber, $version]
      | @tsv
    ' "$index_path" | sort -n | tail -n 1 | cut -f 2
  )

  if [[ -z "$version" ]]; then
    echo "could not resolve latest Terraform $minor.x release" >&2
    exit 1
  fi

  terraform_dir="$work_dir/bin/terraform-$version"
  terraform_zip="$work_dir/downloads/terraform_${version}_${os}_${arch}.zip"
  terraform_url="https://releases.hashicorp.com/terraform/${version}/terraform_${version}_${os}_${arch}.zip"

  echo "::group::Terraform $version"
  mkdir -p "$terraform_dir"
  curl -fsSL --retry 3 "$terraform_url" -o "$terraform_zip"
  curl -fsSL --retry 3 "https://releases.hashicorp.com/terraform/${version}/terraform_${version}_SHA256SUMS" -o "$work_dir/sums"
  verify_download "$(awk -v f="${terraform_zip##*/}" '$2 == f {print $1}' "$work_dir/sums")" "$terraform_zip"
  unzip -q "$terraform_zip" -d "$terraform_dir"
  terraform_version_output=$("$terraform_dir/terraform" version)
  printf '%s\n' "${terraform_version_output%%$'\n'*}"

  PATH="$terraform_dir:$PATH" GOWORK=off TERRAFORMER_TFSTATE_PLAN_TEST=1 go test ./terraformutils \
    -run 'TestPrintTfState(WritesV4ProviderSourceState|CanBeListedByTerraformCLI|CanPlanWithTerraformCLI)$' \
    -count=1 \
    -v
  echo "::endgroup::"
done

# Exercise built-in resources offline with both interpreters. Pin the archive
# hashes published with https://github.com/opentofu/opentofu/releases/tag/v1.11.14.
tofu_version=1.11.14
case "$os-$arch" in
  darwin-amd64) digest=13e8995ddaa5ad321b84bcf48880faccca567ebe1230db579ab159fd15995b60 ;;
  darwin-arm64) digest=bc4025a749d074ccf168b8a24600fcdf95645ad13937c9bd40de90ce55fdc29a ;;
  linux-amd64) digest=8279a6c6d4044899ae77190fc50c40c147615a76aca13ea605d68320c424c2a6 ;;
  linux-arm64) digest=3171726f7b1164af56fb67368742aa851162b8a9a60628ff73b8590e7f22dc73 ;;
esac
archive="tofu_${tofu_version}_${os}_${arch}.zip"
curl -fsSL --retry 3 "https://github.com/opentofu/opentofu/releases/download/v${tofu_version}/${archive}" -o "$work_dir/$archive"
verify_download "$digest" "$work_dir/$archive"
unzip -q "$work_dir/$archive" tofu -d "$work_dir/bin"
PATH="$terraform_dir:$work_dir/bin:$PATH" GOWORK=off TERRAFORMER_TOFU_TEST=1 \
  go test -tags=tfm_select,tfm_github ./cmd ./terraformutils \
  -run 'TestRemoteState(Local|GCS)$|TestPrintTfStateCanBeListedByTerraformCLI$' -count=1 -v
