# CI Build Performance Notes

Terraformer has a large Go dependency graph. CI performance changes should be
measured from completed GitHub Actions runs before validation is removed, gated,
or sharded.

This document records the current native Go/GitHub Actions layout and the
guardrails for future performance work. It intentionally does not propose a
Bazel, Buck2, BuildBuddy, Dagger, Earthly, Pants, or Nix migration.

For the decision timeline that led to this layout, see
[CI Performance History](ci-performance-history.md).

## Where each check runs

A check that runs only at the end of a release finds problems too late. This
table shows where the checks beyond the basic pull request jobs run, and why.

| Check | Pull request | Push to `development-*` | Other |
| --- | --- | --- | --- |
| Allocation budgets | `test (ubuntu-latest)` | Full suite | `main` |
| AWS gap inventory and other `tools/` tests | `test (ubuntu-latest)` | Full suite | `main` |
| Method pruning in the full CLI | `offline (default)`, for code changes | Full suite | `main` |
| Every package with tests has a pull request job | `provider dependency validation` | — | — |
| CLI, docs and credential decision tests, `listcheck` | `test (ubuntu-latest)` and `provider dependency tests` | Full suite | `main` |
| Launcher that isolates tests | `test (ubuntu-latest)` | Full suite | `main`, also on macOS |
| Build profiles | When profile inputs change | — | `offline (profiles)` in CLI regression |
| State compatibility, Terraform 1.9 to 1.14 and OpenTofu | When dependency-sensitive paths change | — | `main`, release |
| Review CLI on Linux | CLI regression | Unit tests in the full suite | Other platforms in the native snapshot |
| Release asset verification | When release files change | — | Every snapshot and tag, with real binaries |
| Generated AWS inventory report | When its inputs change | Yes | `main` |
| Fixture binaries, `go vet ./...`, `tfm_local` command tests | No: every all-provider link is slow | Full suite | `main` |
| Provider schemas and `sensitive.txt` | No: it downloads every provider | Yes | Monthly, dispatch |
| Race tests, Windows publication and recovery | No: about three minutes for two jobs | Yes | Monthly, dispatch |
| Command tests on Windows, with one provider | No: a cold build on a slow runner | Yes | Monthly, dispatch |
| macOS full suite and publication | No: runners are scarce | No | See [macOS](#macos) |
| Functional provider fixtures | No: over an hour of cases, on two runners | No: dispatch the affected ones | `main` runs the affected ones |
| Binary size budgets, native binaries | No: needs six release builds | No: dispatch a [native snapshot](../RELEASE.md) | Release |
| Build comparison | No: builds two revisions from scratch | No | Dispatch on any branch |

### Development branches

A push to a `development-*` branch starts the full Linux suite, lint, the
schema sweep, the race and Windows publication tests, and the inventory
report. A newer push to the same branch cancels them, so several merges in a
row end in one complete result. It never cancels a dispatched run. These runs
are not required checks. They do not repeat the cgo preflight, because pull
requests already ran it, and they do not use macOS runners.

When a push creates a development branch, a short job compares its files with
`main`. If they are the same, as [RELEASE.md](../RELEASE.md#start-the-next-development-branch)
describes, the full suite and the provider qualification do not run again. That
saves about 42 runner minutes per release. Any other result runs them, but the
qualification keeps its `paths` filter.
No other run is skipped because the same files passed before: after a squash
merge that would save only lint (4 to 12 minutes), which also saves the facts
for the next pull requests.

A newer dispatched run on the same branch with the same options replaces the
older one. On `main`, nothing cancels a dispatched run.

### Pull requests that break each other

GitHub tests a pull request merged into the base of that moment. Two green pull
requests (#1344 and #1345) broke the integration branch together. No tool
prevents this. The [merge rules](../AGENTS.md#merging-and-hosted-runs) say when
to update a branch and wait for its checks again.

### macOS

A macOS job can wait up to an hour, and GitHub drops it when no runner comes.

| Event | macOS jobs |
| --- | --- |
| Pull request, push to `development-*` | None |
| Dispatch on another branch | None, unless you set `-f macos=true` |
| Push to `main` | Full suite, but not for a merge titled `chore(deps)` |
| Weekly run on `main` | Full suite; it covers the dependency merges |
| Monthly and dispatched qualification on `main` | Publication |
| Native snapshot | Release binaries on Intel and ARM |
| Tag | None. `release-evidence.py` requires all of the above for the exact commit |

Lint is the longest pull request job without saved facts. A push to a
development branch saves them. GitHub lets a pull request restore caches from
its base branch, so lint then analyzes little more than the change.

### Jobs that never started

GitHub cancels a job when no hosted runner picks it up in about 15 minutes.
This mostly affects macOS. To re-run only those jobs:

```bash
bash .github/scripts/rerun-unstarted.sh --dry-run RUN_ID
bash .github/scripts/rerun-unstarted.sh RUN_ID
```

The script reads GitHub's annotation on each job. It leaves alone jobs that ran
and failed, and jobs that a person or a newer run cancelled.

### Go tests without a network

Linux and macOS jobs run Go tests with `tests/isolation/go-test.sh`. Go compiles
with a network, then each test binary runs [without one](provider-architecture.md#isolation).
Windows jobs cannot do this. Their tests also run on Linux.
The cost is lost in the difference between runners: the tests of the full Linux
suite took 262 seconds [with it](https://github.com/chenrui333/terraformer/actions/runs/52395563736)
and 306 [without](https://github.com/chenrui333/terraformer/actions/runs/52357546553).
The tests of the launcher itself add 33 seconds to `test (ubuntu-latest)`.

## Current PR Job Graph

The pull request `tests` workflow splits dependency-sensitive validation into
visible jobs. Pushes to `main`, scheduled runs and dispatched runs use the full
workflow instead.

| Job | Owns | Preflight helper mode |
| --- | --- | --- |
| `preflight build packages` | `go mod tidy`, `go.mod` / `go.sum` diff, non-fixture package listing and build, then dependency-sensitive vet | `MODE=quick ONLY_BUILD_NON_FIXTURE=1`, then `MODE=quick ONLY_VET_DEPENDENCY_PACKAGES=1` |
| `provider dependency tests` | Provider and command packages outside `pr-core-packages.txt`, then provider registry compatibility via `.github/scripts/terraform-provider-compat.sh` | `MODE=quick ONLY_PROVIDER_COMMAND_TESTS=1`, then `MODE=quick ONLY_TERRAFORM_PROVIDER_COMPATIBILITY=1` |
| `provider dependency validation` | Test coverage check, environment diagnostics, static diff, Terraform state compatibility, and skip markers for phases owned by other jobs | `MODE=full ONLY_CHECK_PR_TEST_COVERAGE=1`, then `MODE=quick` with skip flags |
| `provider dependency preflight` | Aggregates these jobs and `test (ubuntu-latest)` into one required status | Workflow-only aggregate |
| `test (ubuntu-latest)` | Packages in `.github/scripts/pr-core-packages.txt` with a timing summary, then the allocation budgets | `.github/scripts/pr-core-test.sh` |

The aggregate job must require every job that owns part of provider dependency
validation. It should stay small and only report their results.

### Native Go cache

The Linux core, build, lint and provider test jobs use the native Go module and
build caches from a successful `provider dependency preflight (full)` run on
`main`. The key includes OS, architecture, the installed Go version, `go.mod`
and `go.sum`. Only that full job opts into saving `native-preflight-` keys.
The setup action defaults to restore-only, including for provider qualification
on main pushes. Readers can reuse the last matching
toolchain's cache after dependency changes. Go still resolves modules and
validates build inputs. Neither a hit nor a miss changes the commands or
`-count=1` test policy. The pure-Go matrix stays separate.

Jobs that set `CGO_ENABLED=0` cannot use that graph: `net` changes, so every
package importing it is compiled again. `-trimpath` changes every package.
The setup action's `graph` input selects the matching entry and falls back to
the native graph if GitHub evicted it. Only `main` saves these entries.

| Entry | Producer | Pull request readers |
| --- | --- | --- |
| `native-preflight-` | `provider dependency preflight (full)` | Core, build, lint and provider test jobs |
| `full-go-` | `full test (ubuntu-latest)` | `offline (default)`, inventory matrix, provider qualification |
| `profile-go-` | `full test (ubuntu-latest)` | `offline (profiles)`, operations profile check |
| `full-modules-` | `full test (ubuntu-latest)` | `full-go-` and `profile-go-` readers, dependency validation, govulncheck |

[Probe run 51888114621](https://github.com/chenrui333/terraformer/actions/runs/51888114621)
compared each pair on one runner, building the pull request branch after
compiling `main`:

| Step | Native graph (s) | Matching graph (s) |
| --- | ---: | ---: |
| `go build` of the default CLI | 435 | 54 |
| Four profiles in `offline (profiles)` | 388 | 36 |
| `build/check-profiles.sh` | 510 | 162 |

The default CLI was byte-identical. A cold default build took 691 seconds.
The compressed profile graph was 735 MiB and took 374 seconds to compile,
from nothing.

Lint facts are only about 5 MB, and both `main` and development branches save
them. They stay keyed by `go.mod`. Restoring `main`'s facts after a dependency
change did not help: 543 seconds, against 417 without any
([run 51893685458](https://github.com/chenrui333/terraformer/actions/runs/51893685458)).

The repository's cache limit is 10 GB. Do not let pull requests save caches:
a 700 MB `setup-go` copy of the module cache for each one had evicted
`full-go-` and the macOS entries within two hours of a push to `main`.

One set of Linux caches had 6.8 GB, so two sets did not fit. On 27 December,
every merge to `main` saved a new set. The lint facts were evicted with
the old one, and 21 of 56 lint jobs for pull requests and development branches
had none: 11 minutes, against 5 with facts. Two of three macOS jobs compiled
everything again. Older caches are nearly as good as exact ones. With a
fallback, the pull request jobs took the same time as with an exact hit, but
about three times as long without a cache. So a merge titled `chore(deps)`
saves nothing. Release merges, the weekly run and a dispatched run on `main`
save a new set. Dispatch `tests` on `main` after an update of Go or of a large
SDK, when pull request builds become slow.

`trim-go-cache.sh` drops the packages that a job did not use before it saves.
Without it, the pure-Go entry kept old SDK versions and grew with every save.
In [run 52259506447](https://github.com/chenrui333/terraformer/actions/runs/52259506447),
it shrank from 3,660 to 1,402 MiB after the complete full suite. Building
`./cmd` again took 1 second and `go vet ./...` 14. Its readers needed about two
minutes to restore the old entry.

## Full-suite build contract

The Ubuntu/macOS full-suite matrix uses `CGO_ENABLED=0`, matching the published
provider and all-in-one binaries. `go build -p=2 ./cmd` warms the provider
graph without linking an executable. `.github/scripts/build-full.sh`
builds the `./...` package set with serial links. macOS uses `-s -w`
throughout. Linux builds every buildable non-root package with `-s -w`, then links
the root CLI once with the release tags and `-w` so the reader check
can inspect its symbols before cleanup. Linux Build metrics include this
inspection. Keep
`GOFLAGS=-p=1` for this step, tests and vet: two concurrent all-provider links
can exhaust the runner. Tests retain their normal linker and debugging flags.
Linux also tests the selected GitHub command and output package with `tfm_local`.

Only successful full-suite jobs on `main` save the `full-go-` build and
Linux `full-modules-` module caches, keyed by OS, architecture, Go version and
module files. A dependency change can still restore the last graph built
with the same toolchain. macOS downloads its modules: in
[run 51998874897](https://github.com/chenrui333/terraformer/actions/runs/51998874897)
that took 66 seconds, and saving the 732 MB archive took 82 more. Restoring and
verifying it in [run 52054212824](https://github.com/chenrui333/terraformer/actions/runs/52054212824)
took 94.

The scanners restore the Linux modules and save nothing.

These settings retain the complete `go build ./...` (on Linux), `go test ./...`,
and `go vet ./...` package sets. They avoid testing an unshipped cgo-enabled macOS
binary through Apple's external linker, which rejected the large command test
binary with `invalid r_symbolnum`. Go 1.27.5 can also panic with
`machorelocsect: size mismatch` when it links all providers with cgo for
macOS ARM64. External linking splits code above 124 MiB into sections that
start on 16-byte boundaries. Moving a section to fit a 64-byte-aligned
function, such as those in `pierrec/lz4`, invalidates its relocations.
Object size, disk space, `-s -w` and build tags are not the cause
([evidence](https://github.com/chenrui333/terraformer/actions/runs/50940660737)).
[Go CL 854585](https://go.dev/cl/854585) fixes it. Until a release includes
that change, build with `CGO_ENABLED=0`, as published binaries do.
Cgo-specific/race checks, when used, remain separate from this
release-flavor matrix.

The native full preflight runs both compatibility scripts as required phases.
The Linux full-suite job records five 250 ms samples of the `terraformutils`,
AWS and `cmd` fixture benchmarks with `-benchmem -cpu=2`. Download
`linux-benchmarks-<attempt>` from comparable successful runs and use
`benchstat before/benchmarks.txt after/benchmarks.txt`.

`build-metrics-<OS>-<arch>-<attempt>` retains `metrics.json` for 30 days.
The summary compares against the last cached successful main push job for
that OS, architecture and Go version. Build phases require matching cache
states (exact, fallback or cold); benchmark timing medians require matching
CPU models. Check raw samples before attributing changes. Missing baselines
and noisy timing are not failures. An RSS increase above **both** 10% and
128 MiB produces a warning. RSS is the peak of the largest process in each
phase, including child tools such as the linker, not aggregate runner memory.
A command failure is still blocking.

### Opt-in local-state profiles

`bash build/check-profiles.sh` links each native profile twice and requires
byte-identical files. It exercises the command and replay registries with
the tags read from each executable. The PR preflight runs it for changes
to build selection, provider command files, import and plan handling, or
the output package. No profile is published or subject to a size gate.

[Go 1.27.5, Linux/amd64](https://github.com/chenrui333/terraformer/actions/runs/51252468832/job/158314906116)
with cgo disabled, trimmed paths and `-s -w`:

| Profile | Installed bytes | MiB |
| --- | ---: | ---: |
| `infra` | 104,104,096 | 99.28 |
| `cluster` | 59,531,424 | 56.77 |
| `cluster -with vault,okta` | 87,351,456 | 83.30 |

These historical measurements predate the Kubernetes metadata reader and
exclude GCS publication and recovery, not SDKs used by the providers.
The `infra` profile includes all AWS services by default: choosing
`--resources` at runtime cannot prune them. The old `cluster` profile used
reflective typed-client lookups. That form of method discovery affects
linker pruning across the entire executable, including optional providers.

Use `PROFILE_LINK_REPORT=1 bash build/check-profiles.sh` to compare
the default and `-aws-core` registrations at the same revision. The core
build prunes linked constructors, not the Go package compilation graph.
The report includes reflection markers from the Go linker and text symbol
bytes for AWS SDK services and Kubernetes clients. The Helm-only link omits
the Kubernetes command to distinguish shared client dependencies from the
additional typed client and reflection costs. Its difference from `cluster`
is **not** a measurement of reflection alone. `typed_mutators` counts
linked typed-client methods named Apply, Create, Delete, DeleteCollection,
Patch or Update; their presence does not imply that Terraformer invokes
them. Symbol totals exclude type metadata and shared code outside those
packages; only stripped profiles are used for installed byte counts.

In a [same-revision comparison](https://github.com/chenrui333/terraformer/actions/runs/51262711907/job/158348693183)
on Go 1.27.5, Linux/amd64, `infra` was 100.50 MiB and `infra -aws-core`
was 65.65 MiB (34.7% smaller). The linker kept 193 AWS client methods
instead of 812. AWS SDK service text fell from 24,192,937 to 8,197,485
bytes. Neither infra variant showed a reflective method lookup.

That run's `cluster` was 56.91 MiB. The linker marked
`supportsTypedClientResource` for reflection. The typed Kubernetes client
contributed 1,120,602 text bytes including 1,904 mutator symbols, compared
to 4,455 text bytes and no such symbols or reflection markers for Helm alone.

### Regression budgets

The blocking checks below use fixed ceilings, not a moving baseline. They
work without a cache hit or a previous release. Seconds, `ns/op`, RSS and
transfer sizes remain diagnostic. When a change intentionally grows a
budgeted metric, include comparable before/after measurements and the
reason in the PR; update the limit and its boundary fixtures together.
Do not raise a ceiling just because a job failed.

**Method pruning.** Published binaries use the tags in
`build/internal/selection.ReleaseTags`. gRPC's default build registers debug
trace pages that use `html/template`. Template execution looks up methods by
name, so the linker keeps every exported method of every reachable type.
`grpcnotrace` removes the pages; Terraformer never served them.
`validator_novalidatefn` does the same for `go-playground/validator`, which
the IBM and Octopus Deploy SDKs import. Its `validateFn` struct tag calls a
method by name and panics in these builds. No dependency uses that tag.

`check-aws-readers.sh` runs the linker with `-dumpdep` and fails on any
function marked `<ReflectMethod>`. Preflight checks the AWS CLI. The CLI
regression and Linux full jobs check the all-provider CLI, where one such call
anywhere affects every SDK. If it fails, follow the reported caller to its importer.
Look for a build tag or a narrower import before accepting it.
`TestReleaseTagsAgree` rejects a build, qualification or documentation
command with other tags.

[Run 51998532011](https://github.com/chenrui333/terraformer/actions/runs/51998532011)
compared v0.20.0 with this change on one Linux/amd64 runner. Replay output
was byte-identical.

| Measurement | Before | After |
| --- | ---: | ---: |
| `all` | 331.98 MiB | 196.71 MiB |
| IBM only | 39.71 MiB | 28.21 MiB |
| Octopus Deploy only | 29.89 MiB | 23.47 MiB |
| `terraformer version`, `all`, median of 21 | 43.6 ms, 135.1 MiB | 37.7 ms, 108.3 MiB |
| 100,000-row fresh replay, median of 5 | 2.52 s, 441 MiB | 2.53 s, 388 MiB |

[Run 52069341041](https://github.com/chenrui333/terraformer/actions/runs/52069341041)
compared the next set of changes the same way, again with byte-identical
output. Graph rows are for 1,000,000 resources with four links each.

| Measurement | Before | After |
| --- | ---: | ---: |
| `all` | 197.11 MiB | 173.73 MiB |
| Kubernetes only | 38.90 MiB | 24.90 MiB |
| Helm only | 39.76 MiB | 24.83 MiB |
| Azure only | 37.01 MiB | 28.40 MiB |
| `terraformer version`, `all`, median of 41 | 37.1 ms, 108.5 MiB | 32.7 ms, 98.4 MiB |
| 100,000-row fresh replay, median of 5 | 2.46 s, 325 MiB | 2.22 s, 286 MiB |
| Dependency graph in memory, median of 5 | 5.78 s, 731 MiB | 4.77 s, 642 MiB |
| `terraformer-review graph`, median of 5 | 13.1 s, 1,251 MiB | 11.7 s, 1,064 MiB |

Kubernetes and Helm read clusters through `providers/kubernetes/cluster` and
a fixed table of the kinds that client-go knows. Azure Data Factory and Blob
storage are read through `azcore`. The typed Kubernetes clients, the Helm SDK
and those two Azure SDKs link thousands of unused types and methods.
`TestLargePackagesStayUnlinked` rejects a non-test import of them. Tests still
compare the cluster readers with client-go.

`bash .github/scripts/check-cluster-readers.sh --compare` measures native
cluster binaries against v0.16.0 from a full checkout. The probe rejects
reflective lookup and any linked Kubernetes API type or typed client in the
current cluster profile. Its symbol table is not part of the installed byte
count.

`newrelic` imports only the SDK services it uses. Do not import the SDK's
aggregate `newrelic` package, which links the `robertkrimen/otto` interpreter.

**Compiler flags.** Published binaries also use `ReleaseFlags` in
`build/internal/selection`. The flag `-l` turns off inlining for dependencies,
because an inlined function is copied, with its line tables, into each caller.
The standard library, our shared packages and most of the AWS SDK keep it:
without it, the AWS binary grew from 84 to 138 MiB
([run 52174964787](https://github.com/chenrui333/terraformer/actions/runs/52174964787)).
OpenTelemetry's `attribute` and `semconv` packages keep it, too. Without it, the
compiler cannot turn their thousands of variables into data, so every binary
keeps the code that sets them, 0.27 MiB
([run 52392527457](https://github.com/chenrui333/terraformer/actions/runs/52392527457)).
`-trimpath` shortens source paths.
Stack traces show module paths instead of the build machine's directories.
The flags are in `build/internal/selection/release-flags`. Release, comparison
and functional qualification read that file from the revision that they build:
a recovered tag older than v0.23 has no file and gets no flags.

[Run 52180562353](https://github.com/chenrui333/terraformer/actions/runs/52180562353)
built the same source with and without these flags, in MiB:

| Target | all | AWS | DigitalOcean |
| --- | ---: | ---: | ---: |
| linux/amd64 | 174.40 to 163.91 | 84.04 to 80.31 | 23.11 to 22.54 |
| linux/arm64 | 163.56 to 152.81 | 78.63 to 74.69 | 21.50 to 20.81 |
| darwin/amd64 | 182.78 to 172.35 | 87.73 to 84.01 | 23.96 to 23.40 |
| windows/amd64 | not published | 86.48 to 82.79 | 23.81 to 23.25 |
| windows/arm64 | not published | 79.99 to 76.12 | 21.81 to 21.17 |

The cost is more elapsed time in the benchmark that refreshes resources. `BenchmarkRefreshRPC` took
13 to 17% longer, 19 to 41 µs for each resource
([nine alternating rounds](https://github.com/chenrui333/terraformer/actions/runs/52183604663)).
Its test server runs in the same process and was compiled with the same flags,
so this is the cost of both sides together. The client alone, and imports with
real plugins, were not timed.
Replay, state writing and startup did not change beyond noise. Keeping inlining
in cty, HCL, msgpack and protobuf halves that difference, but then a typical provider
binary shrinks by only 0.13 MiB.

Pull request jobs do not use these flags: no cache has objects compiled with
them. The linux/amd64 release job repeats the AWS linkage check with them. `check-provider-size.sh` therefore measures larger binaries than the
release, with its own limits, which stop a little earlier than the release limits.

**Tables.** A table that only its own provider reads has one file for each provider,
with the build tag of that provider: `internal/argumentdefaults` and
`internal/upgrade/replacements`. The review commands read files of any provider, so
every binary keeps all credential rules and the whole inventory catalog. Their entries
are constants, so little code has to build them at each start. Small functions with many
callers are marked `//go:noinline` if their copies take more than 1 KiB. Together this
made the early linux/amd64 build of DigitalOcean 0.19 MiB smaller, and the review binary 0.14 MiB
([run 52538990188](https://github.com/chenrui333/terraformer/actions/runs/52538990188)).

Measured and not adopted:

- `-funcalign=16` on amd64 saves 0.19 MiB for each provider and 1.5 MiB for
  `all`, but replay of 100,000 resources took 0.3 to 2.3% longer. It changes
  nothing on arm64.
- Startup under 20 ms: the first garbage collection takes about 3 ms and 4 MiB
  ([run 52174416826](https://github.com/chenrui333/terraformer/actions/runs/52174416826)).
  To avoid it, package initialization must allocate about 2 MiB less, almost
  all of it in SDKs.
- Peak RSS at startup varies by up to 10 MiB for one unchanged binary, with the
  way its file is cached. Compare fresh copies in alternating rounds.

**AWS readers.** Passing a full SDK client through an interface such as a
paginator can retain hundreds of unrelated methods if reflection becomes
reachable elsewhere in the CLI. Use the defined `*<service>SDKReader` type
at that boundary; do not embed the full client. After changing SDK operation
inputs, run `go generate ./providers/aws` and commit `readers_gen.go`.
`bash tests/isolation/go-test.sh ./providers/aws/internal/genreaders -count=1` regenerates in memory
and compares bytes without changing the checkout. This runs in
`provider dependency tests` and the full provider tests.

The native non-fixture build remains intact. The probes link the shipped
**pure-Go** profiles, keeping the symbol table only for `go tool nm`.
Reproduce with
`bash .github/scripts/check-aws-readers.sh aws` or
`bash .github/scripts/check-aws-readers.sh all`. Neither probe is published.

Both the SDK client and generated reader methods must be present for EC2
`DescribeInstances`, QuickSight `ListFolders` and SageMaker `ListModels`.
The check rejects linked create, delete, update, put, terminate or
`RunInstances` methods for those services and any other linked reader.
Check raw client conversions first if a method reappears. This is not proof
that every possible write operation is absent.

**Allocations.** The Linux full job checks the median of five samples after
saving the artifacts. `test (ubuntu-latest)` runs only the fixtures below, with
the same options: `python3 .github/scripts/build-metrics.py allocations`.
A missing fixture or incomplete sample set fails.
The limits allow roughly 15% growth over [run 49145732138](https://github.com/chenrui333/terraformer/actions/runs/49145732138),
rounded up for small allocation counts. The ReplayPublication baseline is from
[run 52064387074](https://github.com/chenrui333/terraformer/actions/runs/52064387074).

| Fixture | Baseline B/op, allocs/op | Maximum B/op, allocs/op |
| --- | ---: | ---: |
| ReplayPublication (100 rows) | 520,149 / 5,017 | 600,000 / 5,800 |
| SecurityGroupDenseCycleDetection | 63,000 / 786 | 73,000 / 910 |
| ConnectServices parent 400×400 | 63,768 / 1,208 | 74,000 / 1,400 |
| ConnectServices blocks.refs 400×400 | 50,984 / 408 | 59,000 / 480 |
| FilterCleanup 2,000 | 262,304 / 9 | 305,000 / 12 |

**Installed bytes.** Snapshot and tag builds check the verified raw
executables before the draft job can start. Limits are per target, in MiB
(1,048,576 bytes), compared before rounding. The table shows the
baseline and ceiling: [52073077651](https://github.com/chenrui333/terraformer/actions/runs/52073077651)
for `all`, [50949580354](https://github.com/chenrui333/terraformer/actions/runs/50949580354)
for the others. Each non-AWS single-provider binary is also capped at 70 MiB
(largest baseline 61.34 MiB). Medians include AWS but exclude `all`.
Manual recovery of a tag predating the check retains the original matrix
and checksum gates without applying today's ceilings retroactively.

| Target | all | AWS | Median single-provider |
| --- | ---: | ---: | ---: |
| darwin/amd64 | 182.13 / 195 | 82.73 / 89 | 22.58 / 24 |
| darwin/arm64 | 172.68 / 185 | 78.19 / 84 | 21.25 / 23 |
| linux/amd64 | 173.73 / 186 | 79.20 / 85 | 21.80 / 24 |
| linux/arm64 | 163.00 / 175 | 74.13 / 80 | 20.31 / 22 |
| windows/amd64 | — | 81.55 / 88 | 22.46 / 24 |
| windows/arm64 | — | 75.45 / 81 | 20.67 / 22 |

Pull requests check two of them early: `bash .github/scripts/check-provider-size.sh`
links the DigitalOcean and AWS binaries for Linux/amd64. DigitalOcean is close
to the median, so it shows growth of the code that every binary shares.

To replay downloaded artifacts without rebuilding, set `BENCHMARK_DIR`
to the extracted `linux-benchmarks-<attempt>` directory containing
`benchmarks.txt`. Run from the repository root:

```bash
RUNNER_TEMP="${BENCHMARK_DIR:?Set BENCHMARK_DIR to the extracted artifact directory}" python3 .github/scripts/build-metrics.py check-allocations
python3 .github/scripts/check-release-sizes.py release-binary-sizes/sizes.tsv
```

## Helper Modes

`.github/scripts/provider-dependency-preflight.sh` supports these modes and
environment variables:

- `MODE=quick`: classify the PR diff before running dependency-sensitive
  checks. Dependency-sensitive paths run validation, no-match diffs skip
  validation, and diff/classification errors fail closed.
- `MODE=full`: run the full provider dependency preflight. This is used for
  push, scheduled, and workflow-dispatch runs.
- `MODE=release`: run full preflight plus release-only checks.
- `ONLY_BUILD_NON_FIXTURE=1`: run tidy, package listing, and non-fixture
  package build only.
- `ONLY_PROVIDER_COMMAND_TESTS=1`: run provider/cmd package tests only.
  `MODE=quick` leaves out the packages in `pr-core-packages.txt`, which
  `test (ubuntu-latest)` runs on every pull request.
- `ONLY_CHECK_PR_TEST_COVERAGE=1`: fail when a package has tests that no pull
  request job runs.
- `ONLY_VET_DEPENDENCY_PACKAGES=1`: run dependency-sensitive `go vet` only.
- `ONLY_TERRAFORM_PROVIDER_COMPATIBILITY=1`: run Terraform provider
  compatibility only.
- `ONLY_GOVULNCHECK=1`: run the govulncheck source scan used by
  `.github/workflows/govulncheck.yml`.
- `SKIP_BUILD_NON_FIXTURE=1`, `SKIP_PROVIDER_COMMAND_TESTS=1`,
  `SKIP_VET_DEPENDENCY_PACKAGES=1`, and
  `SKIP_TERRAFORM_PROVIDER_COMPATIBILITY=1`: record that the current PR shard
  is skipping phases already owned by dedicated required shards.

Keep new helper modes narrow. Prefer reusing script functions so PR-only jobs
and full preflight stay behaviorally aligned.

## Shard Safety Invariants

Sharding is allowed only when the original package or check coverage is
preserved.

Required invariants:

- The union of shard package lists equals the original package list.
- No package is dropped.
- No package is duplicated unless the duplicate is intentional and documented.
- Empty shards fail unless an empty shard is explicitly expected.
- Fixture/test package exclusions are preserved.
- Diff, path, and package classification errors fail closed.
- Push, scheduled, workflow-dispatch, and release behavior remain unchanged
  unless separately measured and intentionally changed.

Pull request test coverage is checked by:

```bash
MODE=full ONLY_CHECK_PR_TEST_COVERAGE=1 bash .github/scripts/provider-dependency-preflight.sh
```

The core job tests the packages in `pr-core-packages.txt`. The provider job
tests the rest of `go list ./providers/... ./cmd/...`, so the two cannot
overlap. The check fails when a package in `go list ./...` has tests and is in
neither job. Only `tests/kubernetes` is exempt, because the functional fixtures
run it. The full suite, not a pull request, found a broken `tools/` test in
[run 52045173114](https://github.com/chenrui333/terraformer/actions/runs/52045173114).

Non-fixture build package selection must continue to use packages with non-test
Go files and must keep fixture packages out of the build target set. Do not pass
empty packages such as the top-level `providers` package to `go build`.

The PR build job's vet step must keep using `vet_dependency_sensitive_packages` from
`.github/scripts/provider-dependency-preflight.sh`; do not duplicate or narrow
its package list in workflow YAML.

The provider test job's compatibility step must keep using
`.github/scripts/terraform-provider-compat.sh` through
`.github/scripts/provider-dependency-preflight.sh`. It is a single
compatibility test over the command/provider graph, so do not split it further
without multiple completed runs proving a clear long pole.

The blocking govulncheck source scan follows the same non-fixture package
boundary. The root CLI entrypoint and `cmd` package are scanned at package
level because symbol-level analysis of those packages traverses the full
command/provider graph and has been runner-canceled in CI.

Affecting findings fail the scan unless their OSV ID is listed in
`.github/govulncheck-allowlist.txt` with a justification. Only allowlist
findings that have no fixed version and are not reachable from Terraformer,
and remove the entry when the affected dependency is upgraded to a fixed
version.

## Where runner time went

All runs from 27 December 00:00 to 28 December 08:25 UTC, 2026, from the
Actions API: 1,156 runs used 13,244 runner minutes, and their jobs waited
23,941 minutes for a runner. macOS used 532 minutes, and ten macOS jobs never
got a runner. "Calculated" values replace only the changed parts of a measured
run. Waiting depends on the load of GitHub that day, so fewer jobs are the only
part of it that we control.

| Runner minutes | Before | After | After is |
| --- | ---: | ---: | --- |
| Every functional case, median of 14 runs on four runners | 86 | 39 | measured in [run 52259505179](https://github.com/chenrui333/terraformer/actions/runs/52259505179) |
| Dependency merge on `main`, median of six complete ones | 106 | 37 | calculated |
| of these, macOS | 32 to 88 | 0 | |
| Release commit on `main`, v0.22.0 without optional runs | 415 | 264 | calculated |
| Release commit on `main`, v0.21.0 without optional runs | 270 | 201 | calculated |
| Tag, v0.21.0 and v0.22.0 | 91, 96 | same | builds its own binaries |
| Creation of a development branch | 57 | 15 | calculated; for 0.23 these runs were cancelled by hand |
| Complete push to a development branch, median | 56 | 60 | calculated, with the Windows command tests |
| Final head of a pull request, median | 37 | 37 | about 6 less when lint finds its facts |

| Waiting for a runner, minutes | Before |
| --- | ---: |
| Longest wait in the final head of a pull request, median of 47 | 15 |
| Longest wait in a complete development push, median of 11 | 7 |
| All jobs of a dependency merge, median | 77 |
| All jobs of the release commit, v0.21.0 and v0.22.0 | 467, 386 |

Other findings:

- The release commit of v0.22.0 ran every functional case twice, once for the
  push and once dispatched: 89 minutes. v0.21.0 did the same: 54 minutes.
- Compare release builds and the CLI regression took 34 to 37 more minutes per
  release. They are optional: pull requests already run the CLI regression.
- Dispatched qualification runs with the same commit and jobs cost 227 minutes.
- Temporary probe workflows used 2,747 minutes, a fifth of everything.
- Renovate rebased its open pull requests after each merge to `main`. The
  repeated runs used 730 of the 1,172 minutes of its pull requests. Now only
  automerged updates do that. Over 14 days, 96 of 109 forced pushes to the
  others changed no version and solved no conflict. They used 5,236 of all
  64,641 runner minutes and found no problem that an update caused.
- Hosted runners differ by up to 40%, more than the four functional runners
  differed in planned work. The cases mostly wait for their own steps: three at
  a time took as long per case as one at a time.

## Timing Baseline

The final heads of pull requests 1313 to 1332 took a median of 14.3 minutes
from the first run to the last required check, and 44 runner minutes. The
longest wait for a runner in each was a median of 7.2 minutes, so fewer and
shorter jobs help more than extra shards. Lint restored saved facts in 4 of 19
runs: 86 to 177 seconds for its main step, against 463 to 978 without them.
Larger caches had evicted the facts.

"Before" is the median job time of those heads. "After" ran each changed job on
a branch, without a pull request ([first](https://github.com/chenrui333/terraformer/actions/runs/52064387074)
and [second](https://github.com/chenrui333/terraformer/actions/runs/52094996539) run),
so it does not measure pull request wall time.

| Pull request job | Before (s) | After (s) |
| --- | ---: | ---: |
| Lint, one provider changed, [saved facts](https://github.com/chenrui333/terraformer/actions/runs/52082262989) | 602 | 245 |
| Lint, shared package changed, [saved facts](https://github.com/chenrui333/terraformer/actions/runs/52083394205) | 602 | 363 |
| `test (ubuntu-latest)`, now with allocation budgets | 200 | 266, 279 |
| Provider tests: three jobs, now one | 418 | 188, 249 |
| `provider dependency validation` | 168 | 153, 150 |
| `offline (default)`, now with the full pruning check | 198 | 256 |

The first `offline (default)` run took 517 seconds with an outdated build cache.
A push to a development branch ran the [full Linux suite](https://github.com/chenrui333/terraformer/actions/runs/52092637173)
in 511 seconds.

[Main run 49145732138](https://github.com/chenrui333/terraformer/actions/runs/49145732138)
spent 17.6 seconds compiling the provider graph on macOS ARM64, 1,397.6
seconds in Build and 305.6 seconds in Test. Linux took 3.2, 84.5 and 51.9
seconds respectively. The [macOS log](https://github.com/chenrui333/terraformer/actions/runs/49145732138/job/151193217258)
shows 148–204 second intervals from each CLI or fixture `main` line to the
next one or build completion. All seven fixture executables import `cmd`.
Repeated serial links, rather than the warm provider compilation, are the
first place to investigate; these intervals are not linker-only profiles.
Keep the serial links and full fixture coverage while measuring changes:
peak individual build processes were 3,862 MiB on macOS and 8,261 MiB on
Linux.

[Main run 49093648443](https://github.com/chenrui333/terraformer/actions/runs/49093648443)
took 114:11 wall time. Of this, 57:56 elapsed before the full jobs were
created, ending when [the earlier run](https://github.com/chenrui333/terraformer/actions/runs/49086766141)
finished. macOS waited another 2 seconds for a runner, then ran 56:12
(45:41 build, 6:54 test, 0:47 vet). Ubuntu ran 30:56 in parallel. The
macOS build restored a 2.34 GB cache and still spent about 44 minutes
between the CLI and seven fixture `main` package log lines and the next
packages. These are intervals in serial `go build -v`, not isolated linker
measurements. Compare **compile + build** against the old Build step, not
just the new Build step.

[Dependency PR run 49050649110](https://github.com/chenrui333/terraformer/actions/runs/49050649110)
spent 1,029 seconds in the separate registry check and 738 seconds in the
separate vet step despite the overlap with command tests and the package
build. The core job restored an 865 MiB archive but still spent 967 seconds
on tests. On the [full push run 48998215724](https://github.com/chenrui333/terraformer/actions/runs/48998215724),
the restored Linux build cache was only 184 MiB; the full preflight's warm
registry check took 63 seconds versus 909 seconds in its standalone job.
Track both total runner-seconds and the longest shard, including cache restore
time. These baselines are not estimates of wall time saved.

An earlier post-#627 dependency-sensitive PR run showed a near-tie
plateau, not a single dominant long pole. Treat this as one data point, not a
stable average.

Run `27440198139`:

| Job | Duration seconds | Dominant phase |
| --- | ---: | --- |
| `provider dependency Terraform provider compatibility` | 991 | Terraform provider compatibility: 913s |
| `test (ubuntu-latest)` | 983 | PR core test packages: 879s |
| `preflight build packages` | 943 | Build non-fixture packages: 815s |
| `provider dependency tests (cmd)` | 903 | cmd package test shard: 852s |
| `provider dependency vet` | 883 | `go vet`: 852s |
| `provider dependency tests (a)` | 688 | shard `a` tests: 645s |
| `provider dependency tests (b)` | 349 | shard `b` tests: 303s |
| `provider dependency validation` | 152 | utility tests, static diff, Terraform state compatibility |
| `provider dependency preflight` | 2 | aggregate only |

Post-#627, the top three required jobs were within 48 seconds and the top five
were within 108 seconds. More generic sharding is therefore likely to add
maintenance and runner-scheduling overhead unless another completed run shows a
clearer long pole.

## Decision Log

- The build/release audit favored native Go and GitHub Actions optimization
  first. Bazel, Buck2, and BuildBuddy remain deferred because native timing,
  sharding, release fanout cleanup, and artifact measurement still explain the
  bottlenecks.
- Provider-specific builds use the same `tfm_select` and `tfm_<provider>`
  tags as the local builder. No source copy or command-file rewrite is needed.
- Release asset staging and checksum/publish preparation now emit structured
  timing so release fan-in can be measured from real snapshot or tag runs.
- Provider preflight quick mode now fails closed on diff/classification errors.
- PR core tests, provider preflight phases, provider/cmd test shards, vet, and
  Terraform provider compatibility now report timing at the phase/job boundary.
- After run `27440198139`, pause generic sharding. Provider-only narrowing was
  studied and deferred because only 1 of the last 100 merged PRs qualified and
  the current preflight-only upside was capped at roughly 8 seconds by
  `test (ubuntu-latest)`.

## Measurement Workflow

Use completed Actions runs before choosing another optimization:

```bash
gh run list -R chenrui333/terraformer --workflow tests --limit 80
gh run view -R chenrui333/terraformer <run-id> --json jobs,conclusion,createdAt,updatedAt
gh run view -R chenrui333/terraformer <run-id> --job <job-id> --log
```

Record:

- total workflow duration
- `test (ubuntu-latest)` duration and package timing rows from
  `.github/scripts/pr-core-test.sh`
- preflight shard durations
- phase timing rows from `.github/scripts/provider-dependency-preflight.sh`
- setup-go cache behavior
- runner queue/start skew, because it can hide a near-tie plateau

Prefer completed dependency-sensitive PR runs. Do not infer phase timing from
cancelled runs or still-running jobs.

## Future Provider-Only Narrowing Study

Provider-only narrowing was studied and deferred. Do not implement it until the
classifier and expected savings are proven from real PR history.

Current revisit trigger:

- recent PR history has at least 3 isolated provider-only PRs
- completed CI data shows provider preflight shards materially exceeding
  `test (ubuntu-latest)`
- the focused path would improve the required-check critical path, not only one
  non-critical shard

Study plan:

1. Classify recent PRs by changed path type.
2. Count isolated provider-only PRs and estimate how often full dependency
   validation could have been narrowed.
3. Design a fail-closed classifier.
4. Add smoke tests for isolated provider-only changes, multiple provider-only
   changes, mixed changes, full-validation paths, and diff failures.
5. Keep one aggregate required status so branch protection remains clear.

Force full validation for:

- `go.mod` or `go.sum`
- `.github/**`
- `.goreleaser.yaml` or other release configuration
- `build/**`
- `cmd/root.go`
- `cmd/provider_cmd_*`
- shared packages such as `terraformutils/**`
- workflow or script changes
- mixed provider/shared changes
- unknown paths
- diff or classification failures

Focused provider-only validation should still run lightweight shared checks and
must explain in the job summary why focused or full mode was selected.

## Release Performance Notes

On [v0.14.0](https://github.com/chenrui333/terraformer/actions/runs/50544940150),
Provider Preflight ran for 1,097 seconds, followed by six parallel producer
jobs (slowest: Linux amd64, 998 seconds), snapshot verification (162 seconds)
and draft assembly (313 seconds). Two avoidable costs stood out:

- [Provider qualification](https://github.com/chenrui333/terraformer/actions/runs/50531929783/job/155920238629)
  saved a 259,095,785-byte partial graph before the [full preflight](https://github.com/chenrui333/terraformer/actions/runs/50531950018/job/155928957962)
  could populate the same immutable key. Despite exact hits on that archive,
  the non-fixture build took 575 seconds in the [snapshot](https://github.com/chenrui333/terraformer/actions/runs/50540373474/job/155946628822)
  and 566 seconds in the [tag preflight](https://github.com/chenrui333/terraformer/actions/runs/50544940150/job/155960928866).
  The new key starts cold until the first successful full main push preflight.
  Compare cache bytes and build phase timings, not just hit rates.
- Removing unused toolchains took 835 runner-seconds across ten jobs, versus
  921 and 946 across nine jobs in [two](https://github.com/chenrui333/terraformer/actions/runs/50540373474)
  [snapshots](https://github.com/chenrui333/terraformer/actions/runs/50531987807).
  Release jobs, and the others through `.github/scripts/free-disk.sh`, now
  skip removal with at least 40 GiB free on the workspace filesystem. This
  leaves room for a cold build or staging a second copy of the 10.83 GB
  unpacked matrix if hardlinks fail. These totals overlap across jobs and are
  not wall-clock savings.

In [v0.13.20 run 49003717328](https://github.com/chenrui333/terraformer/actions/runs/49003717328),
the four separate all-in-one build steps took 943–1,157 seconds each (4,090
runner-seconds in parallel). The six provider build steps took 958–1,364
seconds each. Provider preflight took 3,010 seconds, including 1,631 seconds
for the non-fixture build. The [same revision's push preflight](https://github.com/chenrui333/terraformer/actions/runs/48998215724)
without the release `-p=1` cap spent 983 seconds on that build. These are
baselines, not predicted wall-clock savings.

The release workflow keeps the preflight, source scan and GoReleaser gates.
[Snapshot 49093660716](https://github.com/chenrui333/terraformer/actions/runs/49093660716)
spent 861 seconds on the non-fixture preflight build with the generic cache;
the main preflight at the same SHA spent 84 seconds with the native cache.
Release preflight reads the latter when the tag supports it. Full-suite jobs,
release preflight, scans and producers run `go mod verify` after setup, even
when a restore did not report an exact cache hit. No producer reuses
objects from the full suite, which compiles with other flags; no release job
saves a validation cache or reuses a previously linked release executable.
Six target jobs now each use one Go cache: Linux and Darwin build the default
`all` first, then link singles; Windows builds singles only. Go can build two
packages at once in preflight and the target jobs, but each target runs just
one binary build at a time. The scanner still uses `-p=1`. Track the slowest
target and total runner time separately from snapshot and draft upload time.

Each artifact includes a producer `SHA256SUMS`. Both the read-only snapshot
and draft jobs download unmerged artifacts. The verifier checks the exact
per-artifact filenames for `cmd/provider_cmd_*.go` (excluding `_test.go`) on
Linux, Darwin and Windows (`.exe`), each for amd64 and arm64, plus four `all`
binaries. Only the binaries and their combined, independently recomputed and
matched SHA-256 manifest go into the draft. Recovery uses the workflow's
verifier with the **tag's** command inventory. Run `bash .github/scripts/test-release-assets.sh`
from the repository root to exercise the checks without building or publishing.

Snapshot runs retain the `release-binary-sizes` TSV artifact (name, bytes)
and report increases greater than both 2% and 1 MiB against the latest
published release. The summary compares verified raw bytes to the existing
Actions ZIPs, including producer manifests; incomplete archive totals show
as unavailable. In snapshot 49093660716, 268 executables totaled 15,680,916,522
bytes versus 4,513,241,292 bytes transferred in ten archives (71.2% smaller).
This measures transfer, not installed size. Keep the existing raw release
names and checksums rather than adding a second asset set or another
compression pass. Size reports do not replace matrix or checksum verification.

## Change Guidelines

- Preserve validation on dependency-sensitive PRs.
- Fail closed when path or package classification fails.
- Keep push, scheduled, workflow-dispatch, and release behavior unchanged unless
  separately measured.
- Prefer two or three deterministic shards over many dynamic shards.
- Keep the aggregate required check clear for branch protection.
- Add timing or shard coverage checks before removing or narrowing validation.
- Do not add another generic shard from a single near-tied run.

## When To Revisit

Rerun the measurement workflow when any of these change:

- one or two more completed post-#627 dependency-sensitive PR runs are available
- provider count grows materially
- dependency updates regularly exceed the PR critical path budget
- Go version or setup-go cache behavior changes
- package timing summaries show a new dominant package group
- release or provider build jobs start competing with PR validation for runner
  time
- a real post-instrumentation snapshot or tag release completes

Bazel, BuildBuddy, Buck2, or another build system should remain a later spike
unless native workflow sharding, path-sensitive validation, cache behavior, and
release artifact movement no longer explain the bottleneck.
