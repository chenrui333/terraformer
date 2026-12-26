#!/usr/bin/env bash
# Exercise free-disk.sh with stub commands; nothing is deleted.
set -euo pipefail

script="$PWD/.github/scripts/free-disk.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir "$work/bin"
cat > "$work/bin/df" <<'STUB'
#!/usr/bin/env bash
if [[ "$1" == -Pk ]]; then
  echo 'Filesystem 1024-blocks Used Available Capacity Mounted'
  echo "/dev/root 1 1 $AVAILABLE 1% /"
fi
STUB
cat > "$work/bin/sudo" <<'STUB'
#!/usr/bin/env bash
echo "$*" >> "$REMOVED"
STUB
chmod +x "$work/bin/df" "$work/bin/sudo"

check() {
  local available=$1 want=$2 got=kept
  rm -f "$work/removed"
  AVAILABLE="$available" REMOVED="$work/removed" PATH="$work/bin:$PATH" bash "$script"
  if [[ -e "$work/removed" ]]; then
    [[ "$(cat "$work/removed")" == 'rm -rf /usr/share/dotnet /usr/local/lib/android /opt/ghc' ]]
    got=removed
  fi
  if [[ "$got" != "$want" ]]; then
    echo "available=$available: toolchains $got, want $want" >&2
    exit 1
  fi
}

check 41943040 kept    # exactly 40 GiB
check 41943039 removed # one KiB short
check 90000000 kept
check '' removed       # unreadable df output cleans up
check - removed
echo 'free-disk checks passed'
