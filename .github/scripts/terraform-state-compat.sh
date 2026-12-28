#!/usr/bin/env bash
# Check generated state with real interpreters. Everything is downloaded first.
# Terraform, OpenTofu and the plugin then run in containers without a network.
set -euo pipefail

# Keep this default list aligned with Terraform minor lines supported by generated state.
minors=${TERRAFORM_COMPAT_MINORS:-"1.9 1.10 1.11 1.12 1.13 1.14"}
work_dir=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/terraformer-state-compat.XXXXXXXX")
child=
cleanup() {
  if [[ -n $child ]] && kill "$child" 2>/dev/null; then wait "$child" || true; fi
  rm -rf "$work_dir"
}
trap cleanup EXIT

# The digests are the ones published with random 3.7.2 and OpenTofu 1.11.14:
# https://github.com/opentofu/opentofu/releases/tag/v1.11.14
random_version=3.7.2
tofu_version=1.11.14
case "$(uname -m)" in
  arm64|aarch64)
    arch=arm64
    random_digest=dc76e4326aec2490c1600d6871a95e78f9050f9ce427c71707ea412a2f2f1a62
    tofu_digest=3171726f7b1164af56fb67368742aa851162b8a9a60628ff73b8590e7f22dc73
    ;;
  x86_64)
    arch=amd64
    random_digest=7b8434212eef0f8c83f5a90c6d76feaf850f6502b61b53c329e85b3b281cba34
    tofu_digest=8279a6c6d4044899ae77190fc50c40c147615a76aca13ea605d68320c424c2a6
    ;;
  *) echo "unsupported arch: $(uname -m)" >&2; exit 1 ;;
esac

# No settings, proxies or keys of the user.
fetch() { env -i PATH="$PATH" HOME=/nonexistent curl -q --fail --silent --show-error --location --retry 3 "$@"; }
download() { # URL FILE DIGEST
  [[ "$3" =~ ^[0-9a-f]{64}$ ]] || { echo "missing checksum for $1" >&2; return 1; }
  fetch "$1" -o "$2"
  if command -v sha256sum >/dev/null; then
    printf '%s  %s\n' "$3" "$2" | sha256sum -c -
  else
    printf '%s  %s\n' "$3" "$2" | shasum -a 256 -c -
  fi
}

mkdir -p "$work_dir/tools/mirror/registry.terraform.io/hashicorp/random"
releases=https://releases.hashicorp.com
fetch "$releases/terraform/index.json" -o "$work_dir/terraform-index.json"
versions=()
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
    ' "$work_dir/terraform-index.json" | sort -n | tail -n 1 | cut -f 2
  )
  if [[ -z "$version" ]]; then
    echo "could not resolve latest Terraform $minor.x release" >&2
    exit 1
  fi
  archive=terraform_${version}_linux_$arch.zip
  fetch "$releases/terraform/$version/terraform_${version}_SHA256SUMS" -o "$work_dir/sums"
  download "$releases/terraform/$version/$archive" "$work_dir/$archive" "$(awk -v f="$archive" '$2 == f {print $1}' "$work_dir/sums")"
  unzip -q "$work_dir/$archive" terraform -d "$work_dir"
  mv "$work_dir/terraform" "$work_dir/tools/terraform-$version"
  rm "$work_dir/$archive"
  versions+=("$version")
done
archive=terraform-provider-random_${random_version}_linux_$arch.zip
download "$releases/terraform-provider-random/$random_version/$archive" \
  "$work_dir/tools/mirror/registry.terraform.io/hashicorp/random/$archive" "$random_digest"
archive=tofu_${tofu_version}_linux_$arch.zip
download "https://github.com/opentofu/opentofu/releases/download/v$tofu_version/$archive" "$work_dir/$archive" "$tofu_digest"
unzip -q "$work_dir/$archive" tofu -d "$work_dir/tools"

export GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=$arch
go test -c -o "$work_dir/tools/state.test" ./terraformutils
go test -c -tags=tfm_select,tfm_github -o "$work_dir/tools/cmd.test" ./cmd

isolated() { # BINARY TESTS [OPTION...]
  local binary=$1 tests=$2
  shift 2
  python3 -B tests/isolation/run.py --mount "$work_dir/tools:/tools" --env TFM_PROVIDER_MIRROR=/tools/mirror "$@" \
    -- "/tools/$binary" -test.run "$tests" -test.v &
  child=$!
  wait "$child"
  child=
}

for version in "${versions[@]}"; do
  echo "::group::Terraform $version"
  isolated state.test 'TestPrintTfState(WritesV4ProviderSourceState|CanBeListedByTerraformCLI|CanPlanWithTerraformCLI)$' \
    --env "TF_BINARY=/tools/terraform-$version"
  echo "::endgroup::"
done
# Exercise built-in resources with both interpreters.
both=(--env "TF_BINARY=/tools/terraform-${versions[-1]}" --env TOFU_BINARY=/tools/tofu)
isolated cmd.test 'TestRemoteState(Local|GCS)$' "${both[@]}"
isolated state.test 'TestPrintTfStateCanBeListedByTerraformCLI$' "${both[@]}"
