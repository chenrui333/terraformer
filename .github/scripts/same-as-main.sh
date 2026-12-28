#!/usr/bin/env bash
# Say whether the checked out commit has exactly the files of main. A new
# development branch starts that way, and main tests the same files.
# Writes same=true to GITHUB_OUTPUT. In every other case it writes nothing, and
# the caller runs its checks.
set -euo pipefail

git fetch --quiet --depth=1 origin refs/heads/main
main="$(git rev-parse FETCH_HEAD)"
if [[ "$(git rev-parse 'HEAD^{tree}')" == "$(git rev-parse "$main^{tree}")" ]]; then
  echo 'same=true' >> "$GITHUB_OUTPUT"
  echo "Same files as main at $main. Its runs test them." | tee -a "$GITHUB_STEP_SUMMARY"
else
  echo "Other files than main at $main. Running every check."
fi
