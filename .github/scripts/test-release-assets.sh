#!/usr/bin/env bash
set -euo pipefail

verifier="$PWD/.github/scripts/release-prebuilt-assets.sh"
sizes="$PWD/.github/scripts/release-sizes.sh"
budgets="$PWD/.github/scripts/check-release-sizes.py"
smoke="$PWD/.github/scripts/smoke-review.py"
check_tag="$PWD/.github/scripts/check-release-tag.sh"
fixture="$(mktemp -d)"
trap 'rm -rf "$fixture"' EXIT
cd "$fixture"
export MODE=snapshot RELEASE_REF=v1.2.3 GITHUB_STEP_SUMMARY=""
export PROVIDER_DIR=providers ALL_DIR=all REVIEW_DIR=review ASSET_DIR=assets
unset REVIEW_BINARIES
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
  review="$REVIEW_DIR/review-binaries-$target"
  mkdir -p "$review"
  echo "$target review" > "$review/terraformer-review-$target$suffix"
  (cd "$review" && hashes terraformer-* > SHA256SUMS)
done

# Review binaries are staged only if the caller asks for them.
for choice in '' false; do
  REVIEW_BINARIES="$choice" bash "$verifier" > log
  (cd "$ASSET_DIR" && hashes -c terraformer_1.2.3_checksums.txt)
  [[ "$(wc -l < assets/terraformer_1.2.3_checksums.txt)" -eq 16 ]]
  if grep -q review assets/terraformer_1.2.3_checksums.txt; then
    echo 'review binary staged by default' >&2
    exit 1
  fi
done
# The release workflow asks for them on every tag push and, by default, on
# recovery and snapshots.
workflow="${verifier%scripts/*}workflows/release.yaml"
grep -Fxq "  REVIEW_BINARIES: \${{ github.event_name == 'push' || inputs.review_binaries || false }}" "$workflow"
sed -n '/^      review_binaries:/,/^  push:/p' "$workflow" | grep -Fxq '        default: true'
REVIEW_BINARIES=true bash "$verifier" > log
(cd "$ASSET_DIR" && hashes -c terraformer_1.2.3_checksums.txt)
[[ "$(wc -l < assets/terraformer_1.2.3_checksums.txt)" -eq 22 ]]
[[ "$(grep -Ec '  terraformer-review-((linux|darwin)-(amd64|arm64)|windows-(amd64|arm64)\.exe)$' \
  assets/terraformer_1.2.3_checksums.txt)" -eq 6 ]]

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
  # A review binary has its own transfer artifact, not the provider's.
  cp .goreleaser-extra/release-assets/terraformer-{a-b,review}-windows-arm64.exe
  printf '%s\t524288\n' {all,provider}-binaries-linux-amd64 {provider,review}-binaries-windows-arm64 > transfer.tsv
  bash "$sizes"
  grep -Fq '| windows-arm64 | 2 | 4.00 | 1.00 | 75.0% |' summary
)

# Exercise exact byte ceilings, Windows names, and the per-target median.
for target in {linux,darwin,windows}-{amd64,arm64}; do
  suffix=""
  if [[ "$target" == windows-* ]]; then
    suffix=.exe
  else
    printf 'terraformer-all-%s\t%d\n' "$target" $((175 * 1048576))
  fi
  printf 'terraformer-aws-%s%s\t%d\n' "$target" "$suffix" $((80 * 1048576))
  printf '%s\t%d\n' "terraformer-a-$target$suffix" $((20 * 1048576)) \
    "terraformer-b-$target$suffix" $((22 * 1048576))
done > sizes.tsv
python3 "$budgets" sizes.tsv > default.log

# The small review binary has its own ceiling and must not lower the median.
for target in {linux,darwin}-{amd64,arm64} windows-{amd64,arm64}.exe; do
  printf 'terraformer-review-%s\t%d\n' "$target" $((7 * 1048576))
done >> sizes.tsv
python3 "$budgets" sizes.tsv > review.log
diff -u default.log review.log
assert_size_failure() {
  sed "$1" sizes.tsv > oversized.tsv
  if python3 "$budgets" oversized.tsv > log 2>&1; then
    echo "unexpectedly accepted $2" >&2
    exit 1
  fi
  grep -Fq "$2" log || { cat log >&2; exit 1; }
}
assert_size_failure "/all-linux-arm64/s/[0-9]*$/$((175 * 1048576 + 1))/" 'exceeds 175 MiB'
assert_size_failure "/aws-linux-arm64/s/[0-9]*$/$((80 * 1048576 + 1))/" 'exceeds 80 MiB'
assert_size_failure "/b-linux-arm64/s/[0-9]*$/$((22 * 1048576 + 1))/" 'single-provider median'
assert_size_failure "/a-windows-amd64/s/[0-9]*$/$((70 * 1048576 + 1))/" 'exceeds 70 MiB'
assert_size_failure "/review-windows-amd64/s/[0-9]*$/$((7 * 1048576 + 1))/" 'exceeds 7 MiB'
assert_size_failure '/all-darwin-arm64/d' 'Missing all-in-one size'

assert_rejected() {
  if bash "$verifier" > log 2>&1; then
    echo "unexpectedly accepted $1" >&2
    exit 1
  fi
  grep -Fq "$2" log || { cat log >&2; exit 1; }
}

(
  export REVIEW_BINARIES=true
  binary="$REVIEW_DIR/review-binaries-windows-arm64/terraformer-review-windows-arm64.exe"
  mv "$binary" "${binary%.exe}"
  assert_rejected 'review binary without .exe' 'Verify\ release\ matrix status=failed'
  echo corrupted > "$binary"
  rm "${binary%.exe}"
  assert_rejected 'corrupt review binary' 'Checksum\ generation status=failed'
  rm -r "${binary%/*}"
  assert_rejected 'missing review target' 'Verify\ release\ matrix status=failed'
  export REVIEW_BINARIES=yes
  assert_rejected 'ambiguous opt-in' 'unsupported REVIEW_BINARIES=yes'
)

# A branch cannot become a release, or reach the GitHub API at all.
mkdir bin
printf '#!/bin/sh\necho "$@" >> "%s/gh-calls"\n' "$fixture" > bin/gh
chmod +x bin/gh
MODE=release RELEASE_REF=development-1 PATH="$fixture/bin:$PATH" \
  assert_rejected 'a release from a branch' 'requires a v-prefixed tag'
[[ ! -e gh-calls ]]

# A snapshot is never named after its branch, such as valid-config or 1-fix.
snapshot_ref="        RELEASE_REF: \${{ inputs.release_tag || (github.event_name == 'push' && github.ref_name) || 'snapshot' }}"
[[ "$(grep -Fxc "$snapshot_ref" "$workflow")" -eq 2 ]]

# Only a vMAJOR.MINOR.PATCH tag of a commit on main may be published.
(
  git init -q -b main tags
  cd tags
  git config user.name test
  git config user.email test@example.com
  save() { git -c commit.gpgsign=false commit -q --allow-empty -m "$1"; }
  save one
  git tag v1.2.3
  git -c tag.gpgsign=false tag -a -m annotated v1.2.4
  git branch v7.0.0
  save two
  git update-ref refs/remotes/origin/main HEAD
  git checkout -q -b side
  save side
  git tag v2.0.0
  for tag in v1x.2.3-foo v1.2 v1.2.3-rc.1 v1.2.3.4 v01.2.3 1.2.3; do git tag "$tag" main; done
  reject_tag() {
    if bash "$check_tag" "$1" > ../log 2>&1; then
      echo "unexpectedly accepted release tag $1" >&2
      exit 1
    fi
    grep -Fq "$2" ../log || { cat ../log >&2; exit 1; }
  }
  bash "$check_tag" v1.2.3
  bash "$check_tag" v1.2.4
  for tag in v1x.2.3-foo v1.2 v1.2.3-rc.1 v1.2.3.4 v01.2.3 1.2.3 '' $'v1.2.3\nx'; do
    reject_tag "$tag" 'vMAJOR.MINOR.PATCH'
  done
  reject_tag v2.0.0 'not on main'
  reject_tag v7.0.0 'does not exist'
  git update-ref -d refs/remotes/origin/main
  reject_tag v1.2.3 'not on main'
)

# build/check-review.sh runs the accepting path with a real binary.
mkdir smoke
assert_smoke_rejected() {
  if python3 -B "$smoke" smoke linux-amd64 1.2.3 abc > log 2>&1; then
    echo "review smoke test accepted $1" >&2
    exit 1
  fi
  grep -Fq "$1" log || { cat log >&2; exit 1; }
}
printf '#!/bin/sh\necho Terraformer 1.2.4\n' > smoke/terraformer-review-linux-amd64
(cd smoke && hashes terraformer-* > SHA256SUMS)
assert_smoke_rejected 'wrong version'
echo '# modified' >> smoke/terraformer-review-linux-amd64
assert_smoke_rejected 'checksum mismatch'
sed 's/linux/darwin/' smoke/SHA256SUMS > sums
mv sums smoke/SHA256SUMS
assert_smoke_rejected 'expected one checksum'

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
