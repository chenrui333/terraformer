#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C

cd .goreleaser-extra/release-assets
wc -c terraformer-* | awk '$2 != "total" {print $2 "\t" $1}' > ../sizes.tsv

# Compare the verified executables to the existing upload ZIPs, including
# their producer manifests. Never re-compress or add files to the release.
{
  printf '### Verified binaries and Actions transfer\n\n'
  printf '| Target | Executables | Raw MiB | ZIP MiB | Reduction |\n|---|---:|---:|---:|---:|\n'
  awk '
    FILENAME == ARGV[1] {zip[$1]+=$2; seen[$1]++; next}
    {
      n=split($1, parts, "-")
      target=parts[n-1] "-" parts[n]; sub(/\.exe$/, "", target)
      family="provider"
      if ($1 ~ /^terraformer-all-/) family="all"
      if ($1 ~ /^terraformer-review-/) family="review"
      expected[family "-binaries-" target]=target
      raw[target]+=$2; count[target]++; raw["Total"]+=$2; count["Total"]++
    }
    END {
      for (name in expected) {
        target=expected[name]
        if (seen[name] != 1 || zip[name] <= 0) missing[target]=missing["Total"]=1
        compressed[target]+=zip[name]; compressed["Total"]+=zip[name]
      }
      for (target in raw) {
        printf "| %s | %d | %.2f | ", target, count[target], raw[target]/1048576
        if (missing[target]) print "n/a | n/a |"
        else printf "%.2f | %.1f%% |\n", compressed[target]/1048576, 100*(1-compressed[target]/raw[target])
      }
    }' "${RUNNER_TEMP}/transfer.tsv" ../sizes.tsv | sort -f
  if [[ -s "$RUNNER_TEMP/latest.json" ]]; then
    jq -r '.assets[] | [.name,.size] | @tsv' "$RUNNER_TEMP/latest.json" > "$RUNNER_TEMP/latest.tsv"
    printf '\n### Binary growth vs %s (>2%% and >1 MiB)\n\n' "$(jq -r .tagName "$RUNNER_TEMP/latest.json")"
    awk 'FILENAME == ARGV[1] {old[$1]=$2; next}
      old[$1] > 0 && $2-old[$1] > 1048576 && $2 > old[$1]*1.02 {
        printf "- `%s`: +%d bytes (+%.1f%%)\n", $1, $2-old[$1], ($2/old[$1]-1)*100
      }' "$RUNNER_TEMP/latest.tsv" ../sizes.tsv
  fi
} >> "$GITHUB_STEP_SUMMARY"
