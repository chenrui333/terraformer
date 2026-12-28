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

## Validation

Use the narrowest validation that matches the change, and broaden it when touching shared behavior or dependencies.

- Renovate config: `npx --yes --package renovate renovate-config-validator renovate.json`
- JSON config formatting: `jq . renovate.json`
- Go module changes: `go mod tidy`
- Build: `go build -v`
- Tests: `go test ./...`
- Static diff check: `git diff --check`

## Merging and Hosted Runs

- Merge only the exact head that was reviewed. A review names the full SHA. Any later push, also a small fix, needs another look. Merge with `python3 .github/scripts/merge-guard.py merge PR REVIEWED_SHA`. It refuses another head, a check that did not succeed, and a result that no run tested. `check` does the same without merging.
- Green checks prove a pull request only with the base of that moment. When the base has moved, test the merge first: `python3 .github/scripts/merge-guard.py start development-NNN PR...`. With several pull requests, name them in the order in which you will merge them. The run counts for the last one, when all the others are merged and nothing else is. Let one person or agent merge at a time: a push to the base in the second before the merge is not detected.
- Merge one risky change at a time, and wait for the run of the integration branch before the next one. Risky means shared packages, the build, workflows, or many providers.
- If a test needs a platform or build profile that pull requests do not run, run it there once and link the run in the pull request. [The check table](docs/ci-build-performance.md#where-each-check-runs) shows what runs where.
- Hosted runners are scarce. Start a run only when the change is complete, name the affected providers, and never start a second run for the same commit and options. Ask for macOS only when the change can behave differently there. Functional cases accept a list (`-f functional=true -f provider=aws,okta`). The schema check accepts one provider (`-f provider=aws`), or all without one.
- A temporary probe workflow needs a `concurrency` group with `cancel-in-progress`, the shared Go setup action, and Linux unless the question is about another system. Delete its branch afterwards.

## Workflow Notes

- Prefer `bash` for non-trivial multi-line shell scripts and loops.
- Use `rg` for repository searches.
- Keep dependency automation changes separate from feature, bug, or cleanup changes.
- Before opening a PR, confirm that the branch is based on its PR base: the open `development-*` branch for release work, or `main`.
