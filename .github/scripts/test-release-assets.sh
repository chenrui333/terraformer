#!/usr/bin/env bash
set -euo pipefail

verifier="$PWD/.github/scripts/release-prebuilt-assets.sh"
sizes="$PWD/.github/scripts/release-sizes.sh"
budgets="$PWD/.github/scripts/check-release-sizes.py"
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

# A missing or duplicate archive must not make the compression gain look
# larger. Raw sizes remain usable even when either GitHub lookup fails.
(
  export RUNNER_TEMP="$fixture" GITHUB_STEP_SUMMARY="$fixture/summary"
  mkdir -p .goreleaser-extra/release-assets
  cd .goreleaser-extra/release-assets
  for binary in terraformer-{a-b,all}-linux-amd64 terraformer-a-b-windows-arm64.exe; do
    dd if=/dev/zero of="$binary" bs=1048576 count=2 2>/dev/null
  done
  cd ../..
  printf '%s\n' '{"tagName":"v1.0.0","assets":[{"name":"terraformer-all-linux-amd64","size":500000}]}' > latest.json
  printf '%s\t524288\n' {all,provider}-binaries-linux-amd64 provider-binaries-windows-arm64 unrelated > transfer.tsv
  bash "$sizes"
  grep -Fq '| Total | 3 | 6.00 | 1.50 | 75.0% |' summary
  grep -Fq '| windows-arm64 | 1 | 2.00 | 0.50 | 75.0% |' summary
  grep -Fq 'terraformer-all-linux-amd64`: +1597152 bytes' summary
  rm latest.json
  printf '%s\t524288\n' all-binaries-linux-amd64 {provider,provider}-binaries-windows-arm64 > transfer.tsv
  bash "$sizes"
  grep -Fq '| linux-amd64 | 2 | 4.00 | n/a | n/a |' summary
  grep -Fq '| windows-arm64 | 1 | 2.00 | n/a | n/a |' summary
  grep -Fq '| Total | 3 | 6.00 | n/a | n/a |' summary
  grep -Fxq $'terraformer-a-b-windows-arm64.exe\t2097152' .goreleaser-extra/sizes.tsv
)

# Exercise exact byte ceilings, Windows names, and the per-target median.
for target in {linux,darwin,windows}-{amd64,arm64}; do
  suffix=""
  if [[ "$target" == windows-* ]]; then
    suffix=.exe
  else
    printf 'terraformer-all-%s\t%d\n' "$target" $((330 * 1048576))
  fi
  printf 'terraformer-aws-%s%s\t%d\n' "$target" "$suffix" $((111 * 1048576))
  printf '%s\t%d\n' "terraformer-a-$target$suffix" $((20 * 1048576)) \
    "terraformer-b-$target$suffix" $((28 * 1048576))
done > sizes.tsv
python3 "$budgets" sizes.tsv
assert_size_failure() {
  sed "$1" sizes.tsv > oversized.tsv
  if python3 "$budgets" oversized.tsv > log 2>&1; then
    echo "unexpectedly accepted $2" >&2
    exit 1
  fi
  grep -Fq "$2" log || { cat log >&2; exit 1; }
}
assert_size_failure "/all-linux-arm64/s/[0-9]*$/$((330 * 1048576 + 1))/" 'exceeds 330 MiB'
assert_size_failure "/aws-linux-arm64/s/[0-9]*$/$((111 * 1048576 + 1))/" 'exceeds 111 MiB'
assert_size_failure "/b-linux-arm64/s/[0-9]*$/$((28 * 1048576 + 1))/" 'single-provider median'
assert_size_failure "/a-windows-amd64/s/[0-9]*$/$((70 * 1048576 + 1))/" 'exceeds 70 MiB'
assert_size_failure '/all-darwin-arm64/d' 'Missing all-in-one size'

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
