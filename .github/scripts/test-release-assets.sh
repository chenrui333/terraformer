#!/usr/bin/env bash
set -euo pipefail

verifier="$PWD/.github/scripts/release-prebuilt-assets.sh"
fixture="$(mktemp -d)"
trap 'rm -rf "$fixture"' EXIT
cd "$fixture"
export MODE=snapshot RELEASE_REF=v1.2.3 GITHUB_STEP_SUMMARY=""
export PROVIDER_DIR=providers ALL_DIR=all ASSET_DIR=assets
mkdir cmd
touch cmd/provider_cmd_{a,b,a_test}.go

hashes() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$@"
  else
    shasum -a 256 "$@"
  fi
}

for target in {linux,darwin,windows}-{amd64,arm64}; do
  dir="$PROVIDER_DIR/provider-binaries-$target"
  mkdir -p "$dir"
  suffix=""
  if [[ "$target" == windows-* ]]; then
    suffix=.exe
  else
    all="$ALL_DIR/all-binaries-$target"
    mkdir -p "$all"
    echo "$target" > "$all/terraformer-all-$target"
    (cd "$all" && hashes terraformer-* > SHA256SUMS)
  fi
  for provider in a b; do
    echo "$target $provider" > "$dir/terraformer-$provider-$target$suffix"
  done
  (cd "$dir" && hashes terraformer-* > SHA256SUMS)
done

bash "$verifier" > log
(cd "$ASSET_DIR" && hashes -c terraformer_1.2.3_checksums.txt)
[[ "$(wc -l < assets/terraformer_1.2.3_checksums.txt)" -eq 16 ]]

assert_rejected() {
  if bash "$verifier" > log 2>&1; then
    echo "unexpectedly accepted $1" >&2
    exit 1
  fi
  grep -Fq "$2" log || { cat log >&2; exit 1; }
}

dir="$PROVIDER_DIR/provider-binaries-windows-arm64"
binary="$dir/terraformer-a-windows-arm64.exe"
cp "$binary" original
mv "$binary" "${binary%.exe}"
assert_rejected 'missing .exe' 'Verify\ release\ matrix status=failed'
mv "${binary%.exe}" "$binary"
cp "$binary" "$dir/terraformer-a_test-windows-arm64.exe"
assert_rejected 'unexpected test build' 'Verify\ release\ matrix status=failed'
rm "$dir/terraformer-a_test-windows-arm64.exe"
cp "$binary" "$PROVIDER_DIR/provider-binaries-linux-arm64/"
assert_rejected 'duplicate basename' 'duplicate binary'
rm "$PROVIDER_DIR/provider-binaries-linux-arm64/terraformer-a-windows-arm64.exe"
: > "$binary"
assert_rejected 'empty binary' 'invalid provider artifact'
echo corrupted > "$binary"
assert_rejected 'corrupt binary' 'Checksum\ generation status=failed'
cp original "$binary"
cp "$dir/SHA256SUMS" original-manifest
cat original-manifest >> "$dir/SHA256SUMS"
assert_rejected 'repeated digest' 'Checksum\ generation status=failed'
rm "$dir/SHA256SUMS"
assert_rejected 'missing manifest' 'Verify\ release\ matrix status=failed'
