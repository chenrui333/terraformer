# Repository Guidance

## Operating Context

- The default branch is `main`.
- This repository is standalone. When using GitHub CLI, pass `-R chenrui333/terraformer` if there is any chance the local remote context could resolve to another repository.
- Use Conventional Commit subjects for commits and pull request titles, for example `chore(deps): ...` or `docs: ...`.
- Keep branch names task-specific. Do not use `codex` in branch names or commit messages.
- Use pull requests for changes to `main`. Branch protection expects the lint and test checks to pass before merging.

## Dependency Automation

- Renovate is the dependency automation path for Go modules and GitHub Actions.
- Do not reintroduce overlapping Dependabot version updates unless explicitly requested.
- Keep Renovate changes small and auditable: adjust `renovate.json`, validate it, and let Renovate regenerate dependency PRs from `main`.
- For large Go dependency backlogs, prefer grouped provider-family updates over broad manual all-at-once bumps.

## Provider Maintenance Guidance

- For provider-support work, read `CLAUDE.md` in addition to this file; it contains the detailed Terraformer provider-maintenance rules.
- New external providers should land the full Terraformer surface together: CLI command, provider and service registration, provider-source mapping, docs, README/provider list when applicable, and tests.
- Use upstream service or provider API clients for discovery, then seed provider-compatible state for refresh. Do not use Terraform provider refresh/import as the inventory discovery mechanism.
- Keep generated HCL secret-free. Prefer environment variables, profiles, or existing provider config paths for authentication, and keep refresh-time auth config separate from generated provider data.
- Apply filters before broad, expensive, or permission-sensitive reads. Skip system, internal, default, or provider-managed resources unless explicitly filtered and verified as safely user-owned.
- Preserve required identity and shape fields through refresh/import fallback. Defer resources with unrecoverable write-only fields, importer mismatches, or unreadable required config into unsupported metadata with evidence.
- Before closing a provider gap issue, compare provider registration, docs, unsupported metadata, and the issue's resource buckets; detect stale or superseded PR branches after parallel provider lanes merge.
- For large provider gap close-outs, report lane closure separately from tracking-issue closure. A lane can be complete while the issue remains open for focused follow-up lanes.
- Treat practical close-out as every reviewed candidate being supported, evidence-backed deferred/unsupported, or assigned to a named remaining lane. Do not chase literal provider parity when broad import would be unsafe or noisy.
- Settings and singleton imports must be gated on durable user-owned configuration, not merely effective API values. Do not claim platform defaults as Terraform-owned state.
- Preserve empty-but-meaningful provider fields, nested state, and source variant markers required for refresh-stable HCL. Reject discovered resources whose source shape is not supported by the Terraform provider.
- Import durable configuration metadata only. Classify high-cardinality row, item, event, or runtime data as unsupported or deferred unless provider read can reconstruct stable configuration.
- Use unsupported metadata to bound future work and prevent repeated resource chasing; turn close-out findings into focused next lanes rather than another open-ended sweep.

## Isolation of Providers (binding)

On 2026-12-27, a test started provider plugins on a developer machine, with the
keys of its shell and an open network. Requests reached real services. So:

- NEVER start Terraform, OpenTofu, a provider plugin or `terraformer import` yourself, on any machine. Not with fake keys, not only for a schema, not with the built-in provider, and not from a new test or script.
- Use this one command, which runs them on GitHub in containers without a network. Limit it to the affected providers:
  `gh workflow run qualify-providers.yml -R chenrui333/terraformer --ref BRANCH -f functional=true -f provider=NAME`
- New code that has to start one of them uses `tests/isolation/run.py`, and a Go test also calls `isolation.Require`. NEVER add a second launcher, a way to switch the check off, or a variable without need. A test rejects other launchers.
- Run Go tests with `bash tests/isolation/go-test.sh PACKAGE`, on Linux or macOS, and not with plain `go test`. A test can miss its fake endpoint, for example after a change of an HTTP client or when a new test runs on old code. Then it has to fail instead of reaching a service.
- NEVER run code of this repository against a real account. NEVER read, print or copy a real credential.

[What starts where, and how it is isolated](docs/provider-architecture.md#isolation).

## Validation

Use the narrowest validation that matches the change, and broaden it when touching shared behavior or dependencies.

- Renovate config: `npx --yes --package renovate renovate-config-validator renovate.json`
- JSON config formatting: `jq . renovate.json`
- Go module changes: `go mod tidy`
- Build: `go build -v`
- Tests: `bash tests/isolation/go-test.sh ./...`
- Static diff check: `git diff --check`

## Merging and Hosted Runs

- Merge only the exact head that was reviewed, after all its checks have succeeded. A review names the full SHA. Any later push, also a small fix, needs another look. Merge with `gh pr merge PR --squash --match-head-commit REVIEWED_SHA`, so that GitHub refuses any other head.
- Green checks prove a pull request only with the base of that moment. If the base got other Go or workflow changes since the checks started, update the branch (`gh pr update-branch PR`) and wait for the checks. The reviewer then confirms that the new head only adds the base.
- Merge one risky change at a time, and wait for the run of the integration branch before the next one. Risky means shared packages, the build, workflows, or many providers.
- If a test needs a platform or build profile that pull requests do not run, run it there once and link the run in the pull request. [The check table](docs/ci-build-performance.md#where-each-check-runs) shows what runs where.
- Hosted runners are scarce. Start a run only when the change is complete, name the affected providers, and never start a second run for the same commit and options. Ask for macOS only when the change can behave differently there. Functional cases accept a list (`-f functional=true -f provider=aws,okta`). The schema check accepts one provider (`-f provider=aws`), or all without one.
- A temporary probe workflow needs a `concurrency` group with `cancel-in-progress`, the shared Go setup action, and Linux unless the question is about another system. Delete its branch afterwards.

## Workflow Notes

- Prefer `bash` for non-trivial multi-line shell scripts and loops.
- Use `rg` for repository searches.
- Keep dependency automation changes separate from feature, bug, or cleanup changes.
- Before opening a PR, confirm that the branch is based on its PR base: the open `development-*` branch for release work, or `main`.
