#!/usr/bin/env bash
# Remove unused toolchains only when the workspace filesystem is short of space.
# Deleting them takes over a minute per job. A cold all-provider build needs
# less than 40 GiB, the same threshold as the release jobs.
set -euo pipefail

available_kib="$(df -Pk . | awk 'NR == 2 {print $4}')"
if ! [[ "$available_kib" =~ ^[0-9]+$ ]] || (( available_kib < 40 * 1024 * 1024 )); then
  sudo rm -rf /usr/share/dotnet /usr/local/lib/android /opt/ghc
fi
df -h .
