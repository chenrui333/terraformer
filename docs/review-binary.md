# Review-only binary

`terraformer-review` contains only the commands that read local files: `graph`,
`compare`, `adopt`, `migration-review`, `migration-diff`, `assess` and `version`. It has no
cloud SDKs, HTTP client, plugin launcher or credentials handling. Use it on a
machine that receives inventories and state snapshots but must not reach a cloud.
All of them write to standard output. Only `assess --private-report FILE` also
creates a file, and it never replaces an existing one.

It cannot discover, import, plan, publish or recover anything. It also lacks
Kubernetes list linking: `--kubernetes-file` with `--cluster-arn` exits 1. Use a
[Kubernetes-enabled build](migration-review.md#choose-a-binary) for that.

## Get it

Releases do not include this binary by default. Build it from a checkout:

```sh
bash build/build-review.sh terraformer-review
GOOS=windows GOARCH=arm64 bash build/build-review.sh terraformer-review.exe
```

The script checks the dependency boundary for that target before linking.
`version` prints `Terraformer dev` and `version --commit` prints `unknown`. To
stamp them, set the linker flags:

```sh
module=github.com/chenrui333/terraformer/version
TERRAFORMER_LDFLAGS="-s -w -X $module.Version=0.20.0 -X $module.GitCommit=$(git rev-parse HEAD)" \
  bash build/build-review.sh terraformer-review
```

`go install .../cmd/review@VERSION` does not work, because the module has
`replace` directives.

If a release does list `terraformer-review-OS-ARCH`, check it against that
release's `terraformer_VERSION_checksums.txt` like any other download, and
install it as `terraformer-review` so that it does not replace the full CLI.

## Differences from the full CLI

Both binaries register the same command code. `build/check-review.sh` compares
their local flags, JSON, diagnostics and exit codes. Expect only these differences:

| | Full CLI | `terraformer-review` |
|---|---|---|
| Name in help, examples and unknown-command errors | `terraformer` | `terraformer-review` |
| `--version` | `terraformer version X` | `terraformer-review version X` |
| `--report` on a review command | `graph writes only to stdout`, exit 1 | `unknown flag: --report`, exit 1 |
| Kubernetes list linking | Kubernetes-enabled builds | Never |

`version` prints `Terraformer X` in both. With `--detailed-exitcode`, 0 is clean,
1 error, 2 drift, 3 incomplete, 4 invalid mapping, 5 unsupported state and 6
ambiguous ownership or identity. [`assess`](assurance.md#fail-a-build) has no such
flag. It exits 0 when the assessment completes, 1 on error and 7 if a gate in
`--fail-on` does not pass.

## Windows

* Save inputs as UTF-8 without a byte order mark. In Windows PowerShell 5.1, `>`
  writes UTF-16, which fails with `invalid inventory JSON`. Use PowerShell 7.4 or
  later, or redirect from `cmd.exe`. CRLF line endings are accepted.
* Read the result from `$LASTEXITCODE`. `$?` is false for every nonzero exit,
  including a completed review with findings.
* Run it from a terminal. Started from Explorer, it prints a notice and exits 1.
* The binaries are not Authenticode signed. The macOS binaries are not notarized.

## Distribution decision

Measured with Go 1.27.5 and release linker flags at `9411d5e8c`:

| Target | Bytes | gzip -9 |
|---|---:|---:|
| darwin/amd64 | 6,069,328 | 2,474,949 |
| darwin/arm64 | 5,576,002 | 2,258,719 |
| linux/amd64 | 5,935,264 | 2,429,892 |
| linux/arm64 | 5,505,184 | 2,171,669 |
| windows/amd64 | 6,140,416 | 2,505,737 |
| windows/arm64 | 5,526,016 | 2,221,115 |

The dependency graph is 160 packages on macOS, 161 on Linux and 164 on Windows.
Each target took 13 to 16 seconds to build on an Apple silicon laptop with an
empty build cache. The median of 50 `version` runs there was 27 ms.

| Option | Result |
|---|---|
| **Opt-in assets in the existing release** | **Chosen.** One tag, version and checksum file. It reuses the existing jobs and runners. The six files add 34.8 MB to a release of about 8.5 GB (v0.18.0). |
| Separate workflow and tag | Rejected. It repeats the scan, verification, draft and immutability steps. A second release can become `latest`, which the install snippet and size comparison read. |
| Homebrew formula only | Useful in addition: it builds from the source archive and needs no release asset. Alone it leaves out Windows and machines without Homebrew. |
| Source only | Still the default. It needs Go and module downloads on some machine, and gives reviewers no published checksum. |

The cost of the chosen option is one build script, one smoke test and a flag that
the release scripts must keep honoring. An opted-in run stores six more artifacts
and compiles 160 packages again per target, because `-trimpath` does not share
the release build cache. It needs no additional runner.

## Opt in to release assets

By default the release has 262 executables and one checksum file. With the option
it has 268 and one. The verifier then requires all six review binaries and
their checksums; it never accepts a partial set.

1. Run the `release` workflow on `main` with an empty `release_tag`, and enable
   both `native_smoke` and `review_binaries`. Each native job also runs
   `.github/scripts/smoke-review.py`, which checks the version, commit, native
   paths and exits 0 to 6.
2. Tag pushes have no inputs. To include the binaries in tagged releases, change
   the workflow in a reviewed pull request before tagging:

   ```yaml
   REVIEW_BINARIES: ${{ github.event_name == 'push' || inputs.review_binaries || false }}
   ```

3. To recover a tag that included them, also set `review_binaries`. Leave it off
   for tags without `build/build-review.sh`; the build fails otherwise.

Published releases are immutable, so the assets cannot be added to one later.
Each review binary has a 7 MiB ceiling and is excluded from the median for
single-provider binaries.

## Draft Homebrew formula

This is a draft, not a published formula. Replace the version and checksum after
the tag exists. It follows the tap's `terraformer` formula and can be installed
beside it.

```ruby
class TerraformerReview < Formula
  desc "Review AWS inventories and Terraform state snapshots offline"
  homepage "https://github.com/chenrui333/terraformer"
  url "https://github.com/chenrui333/terraformer/archive/refs/tags/v0.20.0.tar.gz"
  sha256 "0000000000000000000000000000000000000000000000000000000000000000"
  license "Apache-2.0"
  head "https://github.com/chenrui333/terraformer.git", branch: "main"

  livecheck do
    url :stable
    regex(/^v?(\d+(?:\.\d+)+)$/i)
  end

  depends_on "go" => :build

  deny_network_access!

  def fetch
    system "go", "mod", "download"
  end

  def install
    ENV["CGO_ENABLED"] = "0"
    commit = build.head? ? Utils.git_head(buildpath) : Utils::Git.get_tar_commit_id(cached_download)
    odie "Missing Terraformer source commit" if commit.blank?

    ldflags = %W[
      -s -w
      -X github.com/chenrui333/terraformer/version.Version=#{version}
      -X github.com/chenrui333/terraformer/version.GitCommit=#{commit}
    ]
    system "go", "build", *std_go_args(ldflags:), "./cmd/review"
    generate_completions_from_executable(bin/"terraformer-review", shell_parameter_format: :cobra)
  end

  test do
    assert_equal "Terraformer #{version}", shell_output("#{bin}/terraformer-review version").strip
    assert_match(/\A[0-9a-f]{40}\z/, shell_output("#{bin}/terraformer-review version --commit").strip)
    assert_match "unknown command", shell_output("#{bin}/terraformer-review import 2>&1", 1)

    (testpath/"network.json").write <<~JSON
      {"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[
        {"type":"aws_vpc","status":"complete","resources":[{"id":"vpc-12345678","ownership":"account",
         "evidence":["caller-account"],"config":{"cidr":"10.0.0.0/16","tenancy":"default"}}]}]}
    JSON
    (testpath/"empty.tfstate").write '{"version":4,"resources":[]}'
    review = shell_output("#{bin}/terraformer-review adopt --inventory network.json --state empty.tfstate " \
                          "--bind 1:aws:111111111111:us-east-1 --format json --detailed-exitcode", 2)
    assert_equal "unmanaged", JSON.parse(review).fetch("findings").first.fetch("status")
  end
end
```
