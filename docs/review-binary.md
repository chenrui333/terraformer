# Review-only binary

`terraformer-review` contains only the commands that read local files: `graph`,
`compare`, `adopt`, `migration-review`, `migration-diff`, `assess` and `version`. It has no
cloud SDKs, HTTP client, plugin launcher or credentials handling. Use it on a
machine that receives inventories and state snapshots but must not reach a cloud.
All of them write to standard output. Only `assess --private-report FILE` also
creates a file, and it never replaces an existing one.

The build fails if the binary contains code that can open a connection, look up a
host name or start another program. It ignores AWS, Google and Azure variables and
credential files.

It cannot discover, import, plan, publish or recover anything. It also lacks
Kubernetes list linking: `--kubernetes-file` with `--cluster-arn` exits 1. Use a
[Kubernetes-enabled build](migration-review.md#choose-a-binary) for that.

## Get it

Look for `terraformer-review-OS-ARCH` in the
[release](https://github.com/chenrui333/terraformer/releases). If it is listed, check
it against that release's `terraformer_VERSION_checksums.txt` like any other download, or
run `gh release verify-asset TAG FILE -R chenrui333/terraformer`.
Install it as `terraformer-review`: the README install snippet would name it
`terraformer` and replace the full CLI.

Releases up to v0.20.0 do not include it, and later ones do so only if the maintainer
[opts in](#opt-in-to-release-assets). You can always build it from a checkout:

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

## If `assess` is interrupted

`assess --private-report FILE` removes the file again if the verdict cannot be written,
after Ctrl+C or `SIGTERM`, or if its terminal closes. Under `nohup` it keeps running when
the terminal closes. A forced kill (`SIGKILL`, or End task on Windows) leaves the file
behind. Delete it yourself then. It may be incomplete, and the next run refuses to
replace it.

## Windows

* Save inputs as UTF-8 without a byte order mark. In Windows PowerShell 5.1, `>`
  writes UTF-16, which fails with `invalid inventory JSON`. Use PowerShell 7.4 or
  later, or redirect from `cmd.exe`. CRLF line endings are accepted.
* Read the result from `$LASTEXITCODE`. `$?` is false for every nonzero exit,
  including a completed review with findings.
* `--private-report` gets the permissions of its folder. Only Linux and macOS restrict
  the file to its owner, so choose a folder that others cannot read.
* Run it from a terminal. Started from Explorer, it prints a notice and exits 1.
* The binaries are not Authenticode signed. The macOS binaries are not notarized.

## Distribution decision

Built with Go 1.27.5 and release linker flags during v0.21.0 development, then
[run on native runners](https://github.com/chenrui333/terraformer/actions/runs/52006133162).
Startup is the median of 50 `version` runs. The last column is the released v0.20.0 AWS
binary, which contains the same commands:

| Target | Bytes | gzip -9 | Startup | `terraformer-aws` |
|---|---:|---:|---:|---:|
| darwin/amd64 | 6,440,592 | 2,638,636 | 12 ms | 91,880,320 bytes, 106 ms |
| darwin/arm64 | 5,933,666 | 2,417,764 | 6 ms | 86,669,394 bytes, 33 ms |
| linux/amd64 | 6,295,712 | 2,592,885 | 2 ms | 87,986,336 bytes, 7 ms |
| linux/arm64 | 5,832,864 | 2,322,780 | 2 ms | 82,182,304 bytes, 10 ms |
| windows/amd64 | 6,524,416 | 2,680,899 | 14 ms | 90,551,808 bytes, 27 ms |
| windows/arm64 | 5,890,560 | 2,379,708 | 20 ms | 83,657,216 bytes, 33 ms |

The dependency graph is 164 packages on macOS, 165 on Linux and 168 on Windows. Two
machines with the same toolchain, commit and linker flags produced identical files.

| Option | Result |
|---|---|
| **Six assets in the existing release** | **Preferred.** One tag, version, checksum file and release attestation, and the same gates. It adds 36.9 MB to 8.41 GB (v0.20.0), and about 1.3 job-minutes to a tag run of 94. |
| Separate release line | Rejected. Building and testing takes only about 10 job-minutes, but it needs its own tags, changelog, source scan, native tests, draft and immutable publication. Each release must also avoid becoming `latest`, which the README install snippet and the size comparison read. Private reports pass between both binaries, so users would have to match two versions. |
| Homebrew formula | Useful in addition. It builds from the source archive and needs no release asset. Alone it leaves out Windows and machines without Homebrew. |
| Source only | What you get while the option is off. It needs Go and module downloads on some machine, and gives reviewers no published checksum. |

The release option is off by default. Turning it on commits the project to publishing
and supporting six more unsigned downloads. The assets of a published release cannot be
changed, but a later release can omit them again.

## Opt in to release assets

By default the release has 262 executables and one checksum file. With the option
it has 268 and one. The verifier then requires all six review binaries and
their checksums; it never accepts a partial set. Nothing else counts the assets, and
existing file names do not change. A download pattern such as `terraformer-*-linux-amd64`
also matches the new file.

1. Run the `release` workflow on `main` with an empty `release_tag`, and enable
   both `native_smoke` and `review_binaries`. Each native job also runs
   `.github/scripts/smoke-review.py`. It checks the version, commit, native paths,
   exits 0 to 7, and that `assess` protects and removes its private report.
2. Tag pushes have no inputs. To include the binaries in tagged releases, change
   the workflow in a reviewed pull request before tagging:

   ```yaml
   REVIEW_BINARIES: ${{ github.event_name == 'push' || inputs.review_binaries || false }}
   ```

3. To recover a tag that included them, also set `review_binaries`. Without it, the
   new draft silently omits the six files. Leave it off for tags without
   `build/build-review.sh`; the build fails otherwise.
4. Before you publish, check that the draft lists 269 files.

Each review binary has a 7 MiB ceiling and is excluded from the median for
single-provider binaries.

To compare a review binary with a full CLI of the same version and commit, put it alone
in a directory with its `SHA256SUMS` and pass the full CLI last:

```sh
python3 .github/scripts/smoke-review.py DIRECTORY linux-amd64 VERSION COMMIT ./terraformer-aws-linux-amd64
```

## Draft Homebrew formula

[`terraformer-review.rb`](homebrew/Formula/terraformer-review.rb) is a draft, not a
published formula. No tap contains it. It builds v0.20.0 from the source archive,
installs beside the `terraformer` formula without a conflict, and adds shell completions.
For another version, replace the URL and checksum after the tag exists. Its test needs
no network. Check it in a temporary tap:

```sh
brew style docs/homebrew/Formula/terraformer-review.rb
brew tap-new --no-git local/review
brew trust local/review
cp docs/homebrew/Formula/terraformer-review.rb "$(brew --repository local/review)/Formula/"
brew install --build-from-source local/review/terraformer-review
brew test local/review/terraformer-review
brew uninstall local/review/terraformer-review && brew untap local/review
```

Homebrew denies all network access to the build and the test on macOS. On Linux this
depends on the kernel: before Landlock ABI 10, Homebrew warns that it can only apply part
of the restriction.
