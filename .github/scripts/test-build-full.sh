#!/usr/bin/env bash
# Check which packages build-full.sh builds on each platform, with a stub go.
set -euo pipefail

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin" "$work/repo/.github/scripts"
cp .github/scripts/build-full.sh "$work/repo/.github/scripts/"
# shellcheck disable=SC2016 # expands when the stub runs
echo 'echo "readers $*" >> "$CALLS"' > "$work/repo/.github/scripts/check-aws-readers.sh"
cat > "$work/bin/go" <<'STUB'
#!/usr/bin/env bash
module=github.com/chenrui333/terraformer
case "$1" in
  list) printf '%s\n' "$module" "$module/cmd" "$module/cmd/review" "$module/tests/isolation" "$module/tools/x" ;;
  build) shift; printf '%s\n' "${@#"$module"}" | grep -v '^-' | tr '\n' ' ' >> "$CALLS" ;;
esac
STUB
chmod +x "$work/bin/go"
export CALLS="$work/calls"
builds() { # RUNNER_OS WANT
  : > "$CALLS"
  (cd "$work/repo" && RUNNER_OS="$1" PATH="$work/bin:$PATH" bash .github/scripts/build-full.sh)
  [[ "$(cat "$CALLS")" == "$2" ]] || { echo "$1 built '$(cat "$CALLS")', want '$2'" >&2; exit 1; }
}
builds Linux '/cmd /cmd/review /tests/isolation /tools/x readers all'
builds macOS ' /cmd /cmd/review /tests/isolation /tools/x '
echo 'build-full checks passed'
