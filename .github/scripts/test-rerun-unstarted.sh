#!/usr/bin/env bash
# Exercise rerun-unstarted.sh with a stub gh; nothing is re-run.
set -euo pipefail

script="$PWD/.github/scripts/rerun-unstarted.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir "$work/bin"
cat > "$work/bin/gh" <<'STUB'
#!/usr/bin/env bash
if [[ "$1 $2" == 'run rerun' ]]; then
  echo "${*:3}" >> "$WORK/reruns"
  exit
fi
for arg in "$@"; do
  case "$arg" in
    */jobs\?filter=all*) cat "$WORK/jobs" "$WORK/earlier"; exit ;;
    */jobs\?*) cat "$WORK/jobs"; exit ;;
    */check-runs/*/annotations*) id="${arg#*/check-runs/}"; cat "$WORK/note-${id%%/*}"; exit ;;
  esac
done
exit 1
STUB
chmod +x "$work/bin/gh"

job() { printf '{"id":%s,"name":"%s","conclusion":%s,"steps":%s,"started_at":"%s"}' "${@:1:4}" "${5:-T1}"; }
echo '{"jobs":[]}' > "$work/earlier"
jobs() { local IFS=,; echo "{\"jobs\":[$*]}" > "$work/jobs"; }
lost='[{"message":"The job was not acquired by Runner of type hosted even after multiple attempts"}]'
superseded='[{"message":"Canceling since a higher priority waiting request for tests-1 exists"}]'
check() {
  local want=$1 text=$2
  shift 2
  rm -f "$work/reruns"
  WORK="$work" PATH="$work/bin:$PATH" bash "$script" "$@" 77 > "$work/log" 2>&1
  if [[ "$(cat "$work/reruns" 2>/dev/null)" != "$want" ]] || ! grep -Fq "$text" "$work/log"; then
    echo "want '$want' and '$text', got:" >&2
    cat "$work/reruns" "$work/log" >&2 || true
    exit 1
  fi
}

ok="$(job 1 linux '"success"' '[{}]')"
mac="$(job 2 macos '"cancelled"' '[]')"
intel="$(job 3 intel '"cancelled"' '[]')"
failed="$(job 4 broken '"failure"' '[{}]')"
queued="$(job 5 late null '[]')"
echo "$lost" > "$work/note-2"
echo "$lost" > "$work/note-3"

jobs "$ok" "$mac"
check '77 -R chenrui333/terraformer --job 2' macos
check '' macos --dry-run

# GitHub accepts one job or every failed job. One attempt covers both jobs.
jobs "$ok" "$mac" "$intel"
check '77 -R chenrui333/terraformer --failed' intel

# --failed would repeat a real failure, so only one job can restart per attempt.
jobs "$mac" "$failed" "$intel"
check '77 -R chenrui333/terraformer --job 2' 'Run this again'

jobs "$ok" "$failed" "$queued"
check '' 'No job'

# The next attempt copies the other jobs under new IDs, without annotations.
jobs "$mac" "$failed" "$intel"
mv "$work/jobs" "$work/earlier"
echo '[]' > "$work/note-13"
jobs "$(job 12 macos '"success"' '[{}]' T2)" "$(job 14 broken '"failure"' '[{}]')" "$(job 13 intel '"cancelled"' '[]')"
check '77 -R chenrui333/terraformer --job 13' intel

# A job that lost its runner once and was then cancelled is not that same job.
jobs "$(job 13 intel '"cancelled"' '[]' T2)"
check '' 'No job'
echo '{"jobs":[]}' > "$work/earlier"

# An API failure is not an answer.
rm "$work/note-2"
jobs "$mac"
if WORK="$work" PATH="$work/bin:$PATH" bash "$script" 77 > "$work/log" 2>&1; then
  echo 'unexpectedly accepted a failed annotations request' >&2
  exit 1
fi

# A newer run or a person can also cancel a job before it starts.
echo "$superseded" > "$work/note-2"
jobs "$ok" "$mac"
check '' 'No job'
echo 'rerun-unstarted checks passed'
