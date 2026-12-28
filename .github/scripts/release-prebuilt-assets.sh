#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C

MODE="${MODE:-snapshot}"
PROVIDER_DIR="${PROVIDER_DIR:-.goreleaser-extra/provider-binaries}"
ALL_DIR="${ALL_DIR:-.goreleaser-extra/all-binaries}"
# Tagged releases set this for six SDK-free terraformer-review assets.
REVIEW_BINARIES="${REVIEW_BINARIES:-false}"
REVIEW_DIR="${REVIEW_DIR:-.goreleaser-extra/review-binaries}"
ASSET_DIR="${ASSET_DIR:-.goreleaser-extra/release-assets}"
PHASE_ROWS=""
SCRIPT_STARTED_AT="$(date +%s)"

fail() {
  printf 'release-prebuilt-assets: %s\n' "$*" >&2
  exit 1
}

phase_error() {
  printf 'release-prebuilt-assets: %s\n' "$*" >&2
  return 1
}

section() {
  printf '\n==> %s\n' "$*"
}

markdown_escape() {
  local value="$1"
  value="${value//\\/\\\\}"
  value="${value//|/\\|}"
  value="${value//$'\n'/ }"
  printf '%s\n' "$value"
}

asset_count() {
  [[ -d "$ASSET_DIR" ]] || {
    printf '0\n'
    return 0
  }

  find "$ASSET_DIR" -maxdepth 1 -type f | wc -l | tr -d ' '
}

asset_bytes() {
  local files=("$ASSET_DIR"/*)
  if [[ -f "${files[0]}" ]]; then
    wc -c "${files[@]}" | awk 'END {print $1}'
  else
    printf '0\n'
  fi
}

record_phase() {
  local phase="$1"
  local status="$2"
  local duration="$3"
  local count="$4"
  local bytes="$5"
  local notes="$6"

  PHASE_ROWS+="| $(markdown_escape "$phase") | $status | $duration | $count | $bytes | $(markdown_escape "$notes") |"$'\n'
}

write_step_summary() {
  local exit_code="$1"
  local total_duration
  total_duration="$(($(date +%s) - SCRIPT_STARTED_AT))"

  [[ -n "${GITHUB_STEP_SUMMARY:-}" ]] || return 0

  {
    printf '## Release Asset Timing\n\n'
    printf -- '- Mode: %s\n' "$MODE"
    printf -- '- Result: %s\n' "$([[ "$exit_code" -eq 0 ]] && printf success || printf failed)"
    printf -- '- Total duration seconds: %s\n' "$total_duration"
    printf -- '- Final artifact count: %s\n' "$(asset_count)"
    printf -- '- Final artifact bytes: %s\n\n' "$(asset_bytes)"
    printf '| Phase | Status | Duration seconds | Artifact count | Total bytes | Notes |\n'
    printf '| --- | --- | ---: | ---: | ---: | --- |\n'
    if [[ -n "$PHASE_ROWS" ]]; then
      printf '%s' "$PHASE_ROWS"
    else
      printf '| script startup | failed | 0 | 0 | 0 | no phases completed |\n'
    fi
  } >>"$GITHUB_STEP_SUMMARY"
}

on_exit() {
  local exit_code="$?"
  rm -rf "$verification_dir"
  write_step_summary "$exit_code" || true
  exit "$exit_code"
}

time_phase() {
  local phase="$1"
  local notes="$2"
  shift 2

  section "$phase"
  local started_at ended_at duration status rc count bytes
  started_at="$(date +%s)"
  set +e
  "$@"
  rc="$?"
  set -e
  ended_at="$(date +%s)"
  duration="$((ended_at - started_at))"
  count="$(asset_count)"
  bytes="$(asset_bytes)"

  if [[ "$rc" -eq 0 ]]; then
    status="success"
  else
    status="failed"
  fi

  printf 'release-prebuilt-assets: timing phase=%q status=%s duration=%ss artifacts=%s bytes=%s notes=%q\n' \
    "$phase" "$status" "$duration" "$count" "$bytes" "$notes"
  record_phase "$phase" "$status" "$duration" "$count" "$bytes" "$notes"

  return "$rc"
}

version_from_ref() {
  local ref="${RELEASE_REF:-${GITHUB_REF_NAME:-snapshot}}"
  case "$ref" in
    v*) printf '%s\n' "${ref#v}" ;;
    [0-9]*) printf '%s\n' "$ref" ;;
    *) printf 'snapshot\n' ;;
  esac
}

checksum_assets() {
  local checksum_name="$1"
  local manifests=("$PROVIDER_DIR"/*/SHA256SUMS "$ALL_DIR"/*/SHA256SUMS)
  if [[ "$REVIEW_BINARIES" == true ]]; then
    manifests+=("$REVIEW_DIR"/*/SHA256SUMS)
  fi

  # Hash the staged bytes independently. Never pass downloaded paths to --check.
  if command -v sha256sum >/dev/null 2>&1; then
    (cd "$ASSET_DIR" && sha256sum terraformer-* >"$checksum_name") || return 1
  else
    (cd "$ASSET_DIR" && shasum -a 256 terraformer-* >"$checksum_name") || return 1
  fi
  cat "${manifests[@]}" |
    sort -k2 | diff -u "$ASSET_DIR/$checksum_name" -
}

prepare_asset_dir() {
  rm -rf "$ASSET_DIR" && mkdir -p "$ASSET_DIR"
}

stage_asset_file() {
  local source="$1"
  local destination

  destination="$ASSET_DIR/${source##*/}"

  if [[ -e "$destination" ]]; then
    phase_error "duplicate binary: $destination"
    return 1
  fi
  if ln "$source" "$destination" 2>/dev/null; then
    return 0
  fi

  cp "$source" "$destination"
}

stage_artifacts() {
  local source_dir="$1" family="$2" file relative
  # Keep each download in its own directory so duplicates cannot overwrite
  # one another. Check find itself before consuming even a partial result.
  find "$source_dir" ! -type d -print0 >"$verification_dir/files" || return 1
  while IFS= read -r -d '' file; do
    relative="${file#"$source_dir"/}"
    if [[ ! -f "$file" || -L "$file" || ! -s "$file" ||
          "$relative" != "$family"-binaries-*/* || "$relative" == *$'\n'* ]]; then
      phase_error "invalid $family artifact: $file"
      return 1
    fi
    printf '%s\n' "$relative" >>"$verification_dir/actual" || return 1
    if [[ "${file##*/}" != SHA256SUMS ]]; then
      stage_asset_file "$file" || return 1
    fi
  done <"$verification_dir/files"
}

expected_artifacts() {
  local command provider os arch target suffix
  local providers=()
  for command in cmd/provider_cmd_*.go; do
    [[ -f "$command" && ! -L "$command" && "$command" != *_test.go ]] || continue
    provider="${command#cmd/provider_cmd_}"
    providers+=("${provider%.go}")
  done
  if [[ "${#providers[@]}" -eq 0 ]]; then
    phase_error "no provider commands found"
    return 1
  fi

  for os in linux darwin windows; do
    for arch in amd64 arm64; do
      target="$os-$arch"
      suffix=""
      if [[ "$os" == windows ]]; then
        suffix=".exe"
      else
        printf 'all-binaries-%s/SHA256SUMS\n' "$target"
        printf 'all-binaries-%s/terraformer-all-%s\n' "$target" "$target"
      fi
      if [[ "$REVIEW_BINARIES" == true ]]; then
        printf 'review-binaries-%s/SHA256SUMS\n' "$target"
        printf 'review-binaries-%s/terraformer-review-%s%s\n' "$target" "$target" "$suffix"
      fi
      printf 'provider-binaries-%s/SHA256SUMS\n' "$target"
      for provider in "${providers[@]}"; do
        printf 'provider-binaries-%s/terraformer-%s-%s%s\n' "$target" "$provider" "$target" "$suffix"
      done
    done
  done
}

verify_expected_matrix() {
  expected_artifacts | sort >"$verification_dir/expected" || return 1
  sort "$verification_dir/actual" | diff -u "$verification_dir/expected" -
}

list_staged_assets() {
  find "$ASSET_DIR" -maxdepth 1 -type f -print | sort
}

print_checksums() {
  local checksum_name="$1"

  cat "$ASSET_DIR/$checksum_name"
}

print_asset_size() {
  if command -v du >/dev/null 2>&1; then
    du -sh "$ASSET_DIR"
  else
    printf 'du is unavailable; skipped asset size summary\n'
  fi
}

publish_release() {
  local tag="${RELEASE_REF:-${GITHUB_REF_NAME:-}}"
  [[ -n "$tag" ]] || {
    phase_error "RELEASE_REF or GITHUB_REF_NAME is required for release mode"
    return 1
  }
  [[ "$tag" == v* ]] || {
    phase_error "release mode requires a v-prefixed tag, got: $tag"
    return 1
  }

  if gh release view "$tag" >/dev/null 2>&1; then
    local is_draft
    is_draft="$(gh release view "$tag" --json isDraft --jq '.isDraft')" || return 1
    [[ "$is_draft" == "true" ]] || {
      phase_error "release $tag already exists and is not a draft"
      return 1
    }
    gh release delete "$tag" --yes || return 1
  fi

  local source="https://github.com/${GITHUB_REPOSITORY:-chenrui333/terraformer}/tree/$tag"
  gh release create "$tag" "$ASSET_DIR"/terraformer-* "$ASSET_DIR"/terraformer_*_checksums.txt \
    --draft \
    --verify-tag \
    --title "$tag" \
    --notes "The binaries include files under MPL-2.0. Their source: [terraformutils/tfcompat]($source/terraformutils/tfcompat) and [internal/hcltoken]($source/internal/hcltoken)." \
    --generate-notes
}

case "$MODE" in
  snapshot|release) ;;
  *) fail "unsupported MODE=$MODE; expected snapshot or release" ;;
esac
case "$REVIEW_BINARIES" in
  true|false) ;;
  *) fail "unsupported REVIEW_BINARIES=$REVIEW_BINARIES; expected true or false" ;;
esac

verification_dir="$(mktemp -d "${TMPDIR:-/tmp}/terraformer-release-assets.XXXXXX")"
trap on_exit EXIT

version="$(version_from_ref)"
[[ "$version" != */* ]] || fail "invalid release version"
checksum_name="terraformer_${version}_checksums.txt"

time_phase "Prepare asset directory" "reset $ASSET_DIR" prepare_asset_dir
time_phase "Stage provider binaries" "hardlink/copy from $PROVIDER_DIR" stage_artifacts "$PROVIDER_DIR" provider
time_phase "Stage all-in-one binaries" "hardlink/copy from $ALL_DIR" stage_artifacts "$ALL_DIR" all
if [[ "$REVIEW_BINARIES" == true ]]; then
  time_phase "Stage review-only binaries" "hardlink/copy from $REVIEW_DIR" stage_artifacts "$REVIEW_DIR" review
fi
time_phase "Verify release matrix" "require every command on six targets and four all-in-one binaries" verify_expected_matrix
time_phase "Staged assets" "list staged release assets" list_staged_assets
time_phase "Checksum generation" "write $checksum_name and match producer SHA-256 manifests" checksum_assets "$checksum_name"
time_phase "Checksums" "print $checksum_name" print_checksums "$checksum_name"
time_phase "Asset size" "du -sh $ASSET_DIR" print_asset_size

if [[ "$MODE" == "release" ]]; then
  time_phase "Publish draft release" "gh release create draft for ${RELEASE_REF:-${GITHUB_REF_NAME:-}}" publish_release
fi
