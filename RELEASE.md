# Release Workflow

Use this checklist when cutting a new Terraformer release.

## Inputs

- Decide the semantic version bump before release prep starts.
- Review the current milestone or tracking issue for release-specific blockers.
- Review merged PRs since the previous release and keep the changelog focused on
  user-visible or maintainer-relevant changes.
- Make sure `main` is current and the worktree is clean before publishing.
- Normal provider dependency PRs are covered by the
  `provider-dependency-preflight` CI job. The blocking source vulnerability scan
  runs separately in `govulncheck.yml`.

## Checklist

1. Update [CHANGELOG.md](CHANGELOG.md) with the new version entry.
   - Keep the opening paragraph short and release-oriented.
   - Prefer important toolchain, provider, security, and maintenance changes over
     pasting every generated PR line.
   - Keep the compare link at the end of the entry.
2. Preview GitHub-generated notes for comparison:
   ```sh
   VERSION=v0.11.0
   # Use the actual previous tag name (0.10.0 has no v prefix).
   PREVIOUS_VERSION=0.10.0
   gh api repos/chenrui333/terraformer/releases/generate-notes \
     -f tag_name="$VERSION" \
     -f target_commitish=main \
     -f previous_tag_name="$PREVIOUS_VERSION"
   ```
3. Let the hosted runners do the provider dependency and release preflight. Do
   not run its script by hand: it starts interpreters and plugins
   ([isolation](docs/provider-architecture.md#isolation)). The native snapshot of
   step 5 runs it with `MODE=release`. To find problems earlier, dispatch the
   snapshot on a development branch.
   It verifies `go mod tidy` output, full build coverage, provider and command
   tests, `go vet`, provider/state compatibility scripts, blocking govulncheck
   source package scan, and GoReleaser config. `MODE=full`, which the `tests`
   workflow uses, leaves out govulncheck, because the dedicated workflow runs it.
4. Qualify the exact commit of `main` that you will tag. The merge starts the
   full suites, the scans and the affected functional cases. Start only what is
   missing:
   ```sh
   git fetch origin main
   python3 .github/scripts/release-evidence.py "$(git rev-parse origin/main)"
   ```
   It names the run for each check, or the command that starts it. Wait for
   runs that have not finished. A commit that changed shared code already runs
   every functional case, so a second run adds nothing. Evidence of another
   commit never counts, also not one with the same files. The tag workflow and
   a recovery repeat this check and stop when something is missing.
5. The `release` workflow with an empty `release_tag`, and with `native_smoke`
   and `review_binaries` enabled, is one of these checks. Every `Execute
   snapshot` job must succeed on its hosted platform; a local run does not
   replace one.
   The native snapshot runs `MODE=release` on the hosted Linux runner.
   - To find problems earlier, dispatch the same snapshot on a development
     branch. It cannot publish: a draft needs a pushed tag, or a `release_tag`
     dispatched from `main`. It does not replace the snapshot on `main`.
   - A job cancelled with no steps and the annotation "not acquired by Runner"
     never ran. Within three days, retry only such jobs against the same
     verified artifacts: `bash .github/scripts/rerun-unstarted.sh <run>`.
   - A job with a failed step is an execution failure. Fix it, then repeat the
     whole snapshot on the new commit.
6. Read the upgrade report. The `upgrade` job of the provider qualification on
   `main` imports with earlier releases and with this commit, and compares both.
   ```sh
   run=$(gh run list -R chenrui333/terraformer --workflow qualify-providers.yml --branch main \
     --commit "$(git rev-parse origin/main)" --limit 1 --json databaseId --jq '.[0].databaseId')
   gh run download "$run" -R chenrui333/terraformer -n upgrade-report -D upgrade-report
   ```
   `upgrade-report.md` must say that every case ran and gave the recorded report.
   Name every new `destroy` or `replace` in the upgrade steps of the changelog.
   If it lists a published release as not used yet, do step 11 for that release first.
7. Confirm the GitHub release body, tag, and artifact list are final.
8. Create and push the release tag from the intended `main` commit:
   ```sh
   VERSION=v0.11.0
   git fetch origin main --tags
   git checkout main
   git pull --ff-only origin main
   git tag -a "$VERSION" -m "$VERSION"
   git push origin "$VERSION"
   ```
   The tag push runs the release fanout/fanin workflow and creates a draft
   GitHub release from prebuilt assets. The workflow stops before it builds
   unless the tag is `vMAJOR.MINOR.PATCH`, its commit is on `main` and the
   evidence of step 4 is complete. If it stopped for missing evidence, finish
   that run and re-run the tag run; do not move the tag.
9. Review the draft release, then publish it once the notes and assets are
   final. It must list one file per provider command and target, four
   `terraformer-all`, six `terraformer-review` and one checksum manifest: 269
   files for v0.23.0.
   The draft has only generated notes. Put the text of the changelog there, with
   absolute links, and keep the line about MPL-2.0. A request that changes a
   draft must name the tag again. Without it, GitHub replaces the tag by
   `untagged-...`, and publishing makes that final:
   ```sh
   ID=$(gh release view "$VERSION" -R chenrui333/terraformer --json databaseId --jq .databaseId)
   gh api -X PATCH "repos/chenrui333/terraformer/releases/$ID" \
     -f tag_name="$VERSION" -F body=@notes.md --jq '.tag_name'
   ```
   Publish only if the draft still has the right `tag_name`.
10. Verify the published release:
    - the tag points at the intended `main` commit
    - the release notes match [CHANGELOG.md](CHANGELOG.md)
    - they still have the line of the draft that links the tagged source of the
      MPL-2.0 files, for people who download only a binary
    - expected artifacts and checksums are attached
    - install snippets still match the published artifact names
11. Add the published release to the upgrade suite on the next development
    branch, so that the next release is compared with it. Every release needs this:
    ```sh
    VERSION=v0.24.0
    gh release download "$VERSION" -R chenrui333/terraformer -p '*_checksums.txt' -O - |
      python3 tests/providers/upgrade.py --pin "$VERSION" all >> tests/providers/upgrade.sha256
    ```
    `VERSIONS` in `tests/providers/upgrade.py` must have the version. It already has
    v0.24.0, which takes part as soon as its checksums are there. Add the version
    after it, too. Then run the suite with
    `gh workflow run qualify-providers.yml -R chenrui333/terraformer --ref BRANCH -f upgrade=all`,
    review the new reports that it prints after `GOT`, and record them in `tests/providers/upgrade_expected.json`.

## Start the next development branch

The squash merge into `main` hides the commits of the old development branch.
Without a link, the next merge from `main` conflicts with changes that both
sides already have. Create the new branch with a merge commit that has the
files of `main` and both histories, as `89febf57d` did for 0.24:

```sh
OLD=development-023 NEW=development-024 RELEASE=07defe4a9  # the squash merge
git fetch origin
# Nothing on the old branch may be missing from the release. Stop if this fails.
git diff --exit-code "origin/$OLD" "$RELEASE"
git switch --detach "$RELEASE"
git merge -s ours -m "chore: connect the history of $OLD" "origin/$OLD"
git diff --exit-code "$RELEASE" HEAD
git push origin "HEAD:refs/heads/$NEW"
```

Push the finished merge as the first commit of the branch, not `main` first.
The full suite compares the files of a new branch with `main`. If they are the
same, the runs of `main` count. Otherwise the suite runs. The provider
qualification does the same, but like for any push, it starts only when files
in its `paths` list changed. If a new branch differs from `main` elsewhere, for
example only in `go.sum`, dispatch the qualification yourself.

## Recover a failed tag run

Do not move an existing release tag to repair a workflow failure. After a focused
workflow fix merges, use the `release_tag` input to run the current workflow
definition against the original tagged source:

```sh
gh workflow run release.yaml -R chenrui333/terraformer --ref main \
  -f release_tag=v0.13.17
```

Leave `review_binaries` enabled, so that the draft has the same files as the
tag run. The workflow rejects a recovery without them, and without the
evidence of step 4. Only tags on the commit of v0.22.0 or on an older commit
of `main` are exempt, because that check did not exist yet.
All build and validation checkouts still use that tag. The run's workflow/head
revision may therefore differ from the artifact source commit: verify the tag
target and binary `GitCommit`, not just the run's head SHA. Recovery repeats all
release gates and may replace a draft, but must never replace a published
immutable release.

The shared GoReleaser config-check job uses the pinned tool version from
`GORELEASER_VERSION`, downloads through GitHub's asset API, and verifies the
archive against the upstream checksum manifest before executing it.

## Immutable Releases

Release immutability is enabled for this repository. Treat release tags, notes,
and assets as final before publishing.

- Do not publish a release expecting to replace assets or retarget the tag later.
- If a published release is wrong, prefer a follow-up release over mutating the
  existing one.
- Keep draft/preflight checks ahead of publish so the final release has no asset
  or note churn.

## Notes

- Terraformer version tags use the `v` prefix (e.g. `v0.11.0`) for Go module
  compatibility. Releases before `v0.11.0` used plain tags (`0.9.0`, `0.10.0`).
- The release workflow creates draft releases for manual review before
  publication.
- The GoReleaser config check and release asset assembly preserve the existing
  binary asset names used by README install snippets and downstream packaging.
