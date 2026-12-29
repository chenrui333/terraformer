# SPDX-License-Identifier: Apache-2.0
"""Run one command per process so ru_maxrss is independent for every phase."""

import json
import os
from pathlib import Path
import resource
import statistics
import subprocess
import sys
import time


work = Path(os.environ["RUNNER_TEMP"])
phases = work / "build-phases.jsonl"
metrics = work / "metrics.json"
MIB = 1024 * 1024


def measure(name, command):
    start = time.monotonic()
    status = subprocess.run(command).returncode
    seconds = round(time.monotonic() - start, 3)
    # Largest individual process, including waited-for children such as the
    # linker. Not the sum of concurrent processes or the VM high-water mark.
    rss = resource.getrusage(resource.RUSAGE_CHILDREN).ru_maxrss
    if sys.platform == "linux":
        rss *= 1024  # KiB on Linux; already bytes on Darwin.
    if status < 0:
        status = 128 - status
    row = dict(phase=name, seconds=seconds, peak_rss_bytes=rss, status=status)
    with phases.open("a") as out:
        print(json.dumps(row), file=out)
    print(f"{name}: {seconds}s, peak RSS {rss / MIB:.1f} MiB, exit {status}")
    return status


def benchmark_samples(path):
    cpu = package = ""
    samples = {}
    if path.exists():
        for line in path.read_text().splitlines():
            if line.startswith("cpu: "):
                cpu = line[5:]
            elif line.startswith("pkg: "):
                package = line[5:]
            elif line.startswith("Benchmark"):
                fields = line.split()
                case = samples.setdefault(f"{package}/{fields[0]}", {})
                for value, unit in zip(fields[2::2], fields[3::2]):
                    if unit in ("ns/op", "B/op", "allocs/op"):
                        case.setdefault(unit, []).append(float(value))
    return cpu, samples


# Median B/op and allocs/op on Linux with -cpu=2 -count=5. Independent of cache
# and CPU timing.
ALLOCATION_LIMITS = {
    "cmd/BenchmarkReplayPublication-2": (600_000, 5_800),
    "providers/aws/BenchmarkSecurityGroupDenseCycleDetection-2": (73_000, 910),
    "terraformutils/BenchmarkConnectServices/parent/400x400-2": (74_000, 1_400),
    "terraformutils/BenchmarkConnectServices/blocks.refs/400x400-2": (59_000, 480),
    "terraformutils/BenchmarkFilterCleanup/2000-2": (305_000, 12),
}


def run_budgeted_benchmarks():
    """Pull requests run only the fixtures with a limit, with the full job's options."""
    fixtures = [name.split("/Benchmark") for name in ALLOCATION_LIMITS]
    packages = sorted({"./" + package for package, _ in fixtures})
    names = sorted({"Benchmark" + name.split("/")[0].removesuffix("-2") for _, name in fixtures})
    output = work / "benchmarks.txt"
    with output.open("w") as out:
        status = subprocess.run(["bash", "tests/isolation/go-test.sh", *packages, "-run", "^$", "-bench", f"^({'|'.join(names)})$",
                                 "-benchmem", "-benchtime=250ms", "-count=5", "-cpu=2"], stdout=out).returncode
    print(output.read_text(), end="")
    if status:
        sys.exit("The benchmarks failed; see the output above")


def check_allocations():
    _, samples = benchmark_samples(work / "benchmarks.txt")
    errors = []
    for name, bounds in ALLOCATION_LIMITS.items():
        case = samples.get(f"github.com/chenrui333/terraformer/{name}", {})
        for unit, limit in zip(("B/op", "allocs/op"), bounds):
            values = case.get(unit, [])
            if len(values) != 5 or not all(v >= 0 and v.is_integer() for v in values):
                errors.append(f"{name}: expected five valid {unit} samples, got {values}")
                continue
            median = statistics.median(values)
            print(f"{name}: {median:.0f} {unit}, limit {limit}")
            if median > limit:
                errors.append(f"{name}: {median:.0f} {unit} exceeds {limit}")
    if errors:
        sys.exit("\n".join(errors))


def benchmarks(path):
    cpu, samples = benchmark_samples(path)
    return cpu, {
        name: {unit: statistics.median(values) for unit, values in case.items()}
        for name, case in samples.items()
    }


def delta(value, prior):
    return f" ({(value / prior - 1):+.1%})" if prior else ""


def report():
    previous = json.loads(metrics.read_text()) if metrics.exists() else {}
    rows = [json.loads(line) for line in phases.read_text().splitlines()]
    cpu, cases = benchmarks(work / "benchmarks.txt")
    cache = os.environ["BUILD_CACHE"]
    platform = f"{os.environ['RUNNER_OS']}/{os.environ['RUNNER_ARCH']}"
    go = os.environ["GO_VERSION"]
    sha = os.environ["GITHUB_SHA"]
    current = dict(platform=platform, go=go, sha=sha, cache=cache, phases=rows,
                   cpu=cpu, benchmarks=cases)
    metrics.write_text(json.dumps(current, indent=2) + "\n")

    summary = [f"### {platform}, Go {go}, {cache} cache, `{sha[:12]}`", ""]
    if previous:
        summary.append(f"Baseline: `{previous['sha'][:12]}` ({previous['cache']} cache). "
                       "Phase deltas require the same cache state.")
    else:
        summary.append("No previous main measurements for this runner and Go version.")
    summary += ["", "| Phase | Exit | Seconds | Peak process RSS (MiB) |", "|---|---:|---:|---:|"]
    baseline = {r["phase"]: r for r in previous.get("phases", []) if previous["cache"] == cache}
    for row in rows:
        phase = row["phase"]
        before = baseline.get(phase, {}) if row["status"] == 0 else {}
        seconds, rss = row["seconds"], row["peak_rss_bytes"]
        old = before.get("peak_rss_bytes")
        summary.append(f"| {phase} | {row['status']} | {seconds:.3f}{delta(seconds, before.get('seconds'))} "
                       f"| {rss / MIB:.1f}{delta(rss, old)} |")
        if old and rss > old * 1.1 and rss - old > 128 * MIB:
            print(f"::warning::{phase} peak RSS increased from {old / MIB:.1f} to {rss / MIB:.1f} MiB")

    if cases:
        summary += ["", f"### Fixture medians ({cpu})", "", "| Benchmark | ns/op | B/op | allocs/op |",
                    "|---|---:|---:|---:|"]
        for name, case in cases.items():
            before = previous.get("benchmarks", {}).get(name, {})
            cells = [f"`{name.removeprefix('github.com/chenrui333/terraformer/')}`"]
            for unit in ("ns/op", "B/op", "allocs/op"):
                prior = before.get(unit) if unit != "ns/op" or cpu == previous.get("cpu") else None
                cells.append(f"{case[unit]:,}{delta(case[unit], prior)}")
            summary.append("| " + " | ".join(cells) + " |")
    with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as out:
        print("\n".join(summary), file=out)


if sys.argv[1] == "report":
    report()
elif sys.argv[1] == "allocations":
    run_budgeted_benchmarks()
    check_allocations()
elif sys.argv[1] == "check-allocations":
    check_allocations()
else:
    sys.exit(measure(sys.argv[1], sys.argv[2:]))
