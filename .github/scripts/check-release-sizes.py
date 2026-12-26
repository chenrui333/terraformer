# SPDX-License-Identifier: Apache-2.0
"""Check installed bytes after release matrix and checksum verification."""

from pathlib import Path
import statistics
import sys


# MiB: all-in-one, AWS, median single-provider. Runs 49145744237 (all), 50949580354.
LIMITS = {
    "darwin-amd64": (365, 89, 24),
    "darwin-arm64": (345, 84, 23),
    "linux-amd64": (350, 85, 24),
    "linux-arm64": (330, 80, 22),
    "windows-amd64": (None, 88, 24),
    "windows-arm64": (None, 81, 22),
}
# Optional SDK-free review binary: 5.3 to 5.9 MiB across these targets.
REVIEW_LIMIT = 7
MIB = 1024 * 1024


def check(name, size, limit):
    if size > limit * MIB:
        errors.append(f"{name}: {size} bytes exceeds {limit} MiB")


errors = []
providers = {target: {} for target in LIMITS}
for line in Path(sys.argv[1]).read_text().splitlines():
    filename, raw = line.split("\t")
    prefix, system, arch = filename.removesuffix(".exe").rsplit("-", 2)
    target = f"{system}-{arch}"
    if not prefix.startswith("terraformer-") or prefix in providers[target] or int(raw) <= 0:
        sys.exit(f"Invalid size entry: {line}")
    providers[target][prefix] = int(raw)

for target, (combined, aws, median) in LIMITS.items():
    binaries = providers[target]
    if combined is not None:
        if "terraformer-all" not in binaries:
            sys.exit(f"Missing all-in-one size for {target}")
        check(f"terraformer-all-{target}", binaries.pop("terraformer-all"), combined)
    if "terraformer-review" in binaries:
        check(f"terraformer-review-{target}", binaries.pop("terraformer-review"), REVIEW_LIMIT)
    if "terraformer-aws" not in binaries:
        sys.exit(f"Missing AWS size for {target}")
    for prefix, size in binaries.items():
        check(f"{prefix}-{target}", size, aws if prefix == "terraformer-aws" else 70)
    typical = statistics.median(binaries.values())
    print(f"{target}: median single-provider {typical / MIB:.2f} MiB, limit {median} MiB")
    check(f"{target} single-provider median", typical, median)

if errors:
    sys.exit("\n".join(errors))
