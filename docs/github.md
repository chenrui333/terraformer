### Use with GitHub

Example:

```
 ./terraformer import github --owner=YOUR_ORGANIZATION --resources=repositories
 ./terraformer import github --owner=YOUR_ORGANIZATION --resources=repositories --filter=repository=repo-one:repo-two

  ./terraformer import github --owner=YOUR_ORGANIZATION --resources=repositories --base-url=https://your-enterprise-github-url
```

Typed filters alone now select only the named types within `repositories` or
`teams`. For example, `--filter=repository=repo-one:repo-two` reads those
repositories directly, without reading their webhooks, collaborators, keys or
branch protections. To include children, also select their types. A single
filter lists alternatives; repeated filters for one type intersect. Put single
quotes around each composite ID so the colon stays part of the ID:

```bash
terraformer import github --owner=demo --resources=repositories --filter="branch_protection='repo-one:release/*'"
terraformer import github --owner=demo --resources=teams --filter="team_repository='222:repo-one'"
```

Team IDs are numeric. Team memberships use `team_id:login`; repository
collaborators and deploy keys use `repository:login` and `repository:key_id`.
A child-only selection discovers its parents without exporting them. A
webhook ID or branch protection node ID alone cannot identify a repository,
so it still requires repository enumeration. Without typed filters, or when
you combine a typed filter with a global filter such as
`Name=repository;Value=repo-one`, Terraformer keeps all types in the selected
service available for filtering after refresh.

With several owners, each filter applies to every owner. Terraformer logs a
warning and continues when an organization has no repository or team that
matches. GitHub reports a private repository the token cannot read in the same
way. Other errors, such as denied access, still stop the import.

`github_repository_collaborator` covers direct grants only, not access from
organization ownership, teams or the base permission. `github_team_membership`
covers a team's immediate members, not members of its child teams. Listing
team members needs GitHub GraphQL read access. Earlier versions also exported
the inherited entries. Remove those from existing configuration and state
without destroying them: applying them creates direct grants.

Branch protection discovery needs GitHub GraphQL read access. For users
without admin access, GitHub can return an empty list instead of an error. If
the list is empty and the user is not a repository admin, the import fails.

Terraformer enumerates classic rule patterns (including wildcards with no
matching branch) rather than treating each protected branch as a rule.
Rulesets are not classic rules.
Team grants to repositories outside the selected organization are skipped.

Set `GITHUB_TOKEN` in the environment. For GitHub App authentication instead,
set `GITHUB_APP_ID`, `GITHUB_APP_INSTALLATION_ID` and `GITHUB_APP_PEM_FILE`.
The last variable takes the PEM contents, not a file path.

For GitHub Enterprise, set `GITHUB_BASE_URL` to the trusted HTTPS endpoint
before discovery and replay. An explicit `--base-url` overrides it during
discovery. For example, `https://git.example.org` and
`https://git.example.org/api/v3/` select the same server. App token exchange,
discovery, refresh and the generated provider use that same REST endpoint.
Replay rejects a different host or path, including switching between a private
server and GitHub.com. GitHub.com and hosted `ghe.com` tenants use HTTPS
port 443; self-hosted servers may use custom ports. Terraformer writes the
selected API URL even for GitHub.com so that later environment changes cannot
redirect Terraform credentials. It never writes authentication values to
`provider.tf`.

`plan github` rejects `--token`. If you used that flag for a previous plan,
rotate the token and securely remove the old plan and its copies before
regenerating it.

#### Rate limits

When GitHub limits the request rate, Terraformer waits and continues where it
stopped. It waits at most five minutes in total for one command, over all owners
and services. Choose another limit with `--rate-limit-wait`:

```sh
# Do not wait at all.
terraformer import github --owner=demo --resources=repositories --rate-limit-wait=0
# Wait until an hourly limit starts again.
terraformer import github --owner=demo --resources=repositories --rate-limit-wait=1h
```

Terraformer follows the times that GitHub sends, for the hourly limits of REST
and GraphQL and for the secondary limits. If a wait does not fit into the rest of
the budget, the import stops at once, reports `rate-limit`, and says when to run
it again. A missing permission is never tried again.

If GitHub answers a read with status 502, 503 or 504, Terraformer tries again up
to four times, with short waits from the same budget. If GitHub is still not
available, only the service that needs the answer fails.

This covers discovery. Afterwards the GitHub provider plugin reads each object
with its own rules. When it meets a limit, it waits until the limit ends, which
can take an hour. `--rate-limit-wait` does not change that.

Specify at least one organization with `--owner`. For multiple owners, keep
`{provider}` in `--path-pattern`: it expands to `github/<owner>`. Terraformer
rejects duplicate owners and colliding destinations before discovery. When
using a custom single-owner path without `{provider}`, use a different output
directory for each organization.

Terraformer verifies the organization's numeric ID at the selected endpoint
before discovery and again before publication. `user_ssh_keys` is different:
it reads the authenticated user's keys and verifies the user ID via `/user`.
Mixed imports verify both IDs. Rotating a token does not change ownership
if the relevant IDs stay the same. Saved plans replay offline using the
verified scope; older plans without that scope must be regenerated. Back
up older output and use a fresh directory before reconciling Terraform state,
especially when changing filters or replacing per-branch output with rules.

`--resources='*'` imports memberships and blocks once, under
`members/` and `organization_blocks/` respectively.
Use `--excludes=members` with the wildcard to skip membership discovery.

`--resources=organization` writes both types under `organization/`.
Do not combine it with either individual service.
`--resources='*,organization'` also selects both individual
services and is rejected unless exclusions remove the overlap.
`organization_webhooks` is separate. Exclusions apply to service names, not
to types inside the aggregate.

GitHub [removed Projects (classic)](https://github.blog/changelog/2024-05-23-sunset-notice-projects-classic/).
[Provider 6.13.0 cannot read classic projects](https://github.com/integrations/terraform-provider-github/blob/v6.13.0/github/resource_github_organization_project.go#L74-L75).
Projects V2 boards are not replacements for `github_organization_project` in
state. Remove `organization_projects` and any classic project filters, back
up existing state and regenerate affected plans in a fresh directory.

If a previous wildcard import created both layouts, back up the states and
choose one layout before applying Terraform. Existing files and state are not
moved or removed. To keep the aggregate layout, select `organization` and any
other non-overlapping services explicitly instead of using `*`.

The services below cover settings that live beside a repository. Filters take
the ID shown and, like the others, read only the named repository when the ID
contains one:

| Service | Resource | ID |
|---|---|---|
| `repository_rulesets` | `github_repository_ruleset` | ruleset number |
| `organization_rulesets` | `github_organization_ruleset` | ruleset number |
| `repository_environments` | `github_repository_environment` | `repository:environment` |
| `repository_environments` | `github_repository_environment_deployment_policy` | `repository:environment:policy` |
| `actions_permissions` | `github_actions_organization_permissions` | organization login (explicit filter required) |
| `actions_permissions` | `github_actions_organization_workflow_permissions` | organization login (explicit filter required) |
| `actions_runner_groups` | `github_actions_runner_group` | group number |
| `environment_variables` | `github_actions_environment_variable` | `repository:environment:NAME` |
| `actions_variables` | `github_actions_variable` | `repository:NAME` |
| `actions_variables` | `github_actions_organization_variable` | `NAME` |
| `issue_labels` | `github_issue_label` | `repository:label` |

A repository import leaves out rulesets it inherits, and an organization import
leaves out enterprise rulesets. Rulesets with the `repository` target are
logged and skipped because provider 6.13.0 does not support them. Private
repositories whose plan has no rulesets are logged and skipped; any other
denied request stops the import. The labels GitHub creates with a repository
are skipped unless you select them by ID. Actions variables are plain text:
their values are written to configuration and state. Terraformer never reads
Actions secrets.

GitHub returns effective organization permissions even for unconfigured
defaults. Terraformer logs and skips policies without a typed ID filter.
To take ownership, explicitly select each policy by organization. Match
`--owner` exactly, including case. A case mismatch stops the import; filters
for another organization skip this owner.

```sh
terraformer import github --owner=demo --resources=actions_permissions \
  --filter=actions_organization_permissions=demo \
  --filter=actions_organization_workflow_permissions=demo
```

If `enabled_repositories` is `selected` but no repositories are enabled,
import stops: provider 6.13.0 omits the block required for later updates.

`actions_runner_groups` skips default and enterprise-inherited groups. Allow
read access to group repository selections as well as the groups themselves.
For `environment_variables`, encode a colon in the environment as `??` in
the ID. Names that cannot round-trip through that encoding are rejected.
Environment variable values are exported only when you explicitly select
`--resources=environment_variables` or include that service in a list without
`*`. A wildcard never lists environment variables, even if combined with
other selectors. Repository and organization variables remain part of
`actions_variables`.

Supported resources:

*   `actions_permissions`
    * `github_actions_organization_permissions`
    * `github_actions_organization_workflow_permissions`
*   `actions_runner_groups`
    * `github_actions_runner_group`
*   `actions_variables`
    * `github_actions_organization_variable`
    * `github_actions_variable`
*   `environment_variables`
    * `github_actions_environment_variable`
*   `issue_labels`
    * `github_issue_label`
*   `members`
    * `github_membership`
*   `organization_blocks`
    * `github_organization_block`
*   `organization_rulesets`
    * `github_organization_ruleset`
*   `organization_webhooks`
    * `github_organization_webhook`
*   `repositories`
    * `github_branch_protection`
    * `github_repository`
    * `github_repository_collaborator`
    * `github_repository_deploy_key`
    * `github_repository_webhook`
*   `repository_environments`
    * `github_repository_environment`
    * `github_repository_environment_deployment_policy`
*   `repository_rulesets`
    * `github_repository_ruleset`
*   `teams`
    * `github_team`
    * `github_team_membership`
    * `github_team_repository`
*   `user_ssh_keys`
    * `github_user_ssh_key`

Notes:
* Webhooks with a secret are skipped with a warning. GitHub returns only a mask
  instead of the secret, and updating a webhook without its secret removes it.
  To manage such a webhook, write its configuration yourself with the real
  secret from a variable, then run `terraform import`.
* Webhooks whose delivery URL may contain a credential are also skipped: URLs
  with user information, a query string, a token-like path segment, or a known
  service such as Slack or Discord. This check cannot recognize every token, so
  review the remaining URLs before sharing the output.
* Older plans and state can contain the `********` mask as the secret. Do not
  apply changes to those webhooks: that would set the mask as the secret.
  Terraformer rejects saved plans that contain it.
