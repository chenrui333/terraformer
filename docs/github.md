### Use with GitHub

Example:

```
 ./terraformer import github --owner=YOUR_ORGANIZATION --resources=repositories
 ./terraformer import github --owner=YOUR_ORGANIZATION --resources=repositories --filter=repository=repo-one:repo-two

  ./terraformer import github --owner=YOUR_ORGANIZATION --resources=repositories --base-url=https://your-enterprise-github-url
```

The `repository` filter matches repository names. It does not restrict discovery
or filter other resource types such as repository webhooks.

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

Specify at least one organization with `--owner`. For multiple owners, keep
`{provider}` in `--path-pattern`: it expands to `github/<owner>`. Terraformer
rejects duplicate owners and colliding destinations before discovery. When
using a custom single-owner path without `{provider}`, use a different output
directory for each organization.

`--resources='*'` imports memberships, blocks and projects once, under
`members/`, `organization_blocks/` and `organization_projects/` respectively.
Use `--excludes=members` with the wildcard to skip membership discovery.

For compatibility, `--resources=organization` still writes all three types
under `organization/`. Do not combine it with any of those individual
services. `--resources='*,organization'` also selects all three individual
services and is rejected unless exclusions remove the overlap.
`organization_webhooks` is separate. Exclusions apply to service names, not
to types inside the aggregate.

If a previous wildcard import created both layouts, back up the states and
choose one layout before applying Terraform. Existing files and state are not
moved or removed. To keep the aggregate layout, select `organization` and any
other non-overlapping services explicitly instead of using `*`.

Supports only organizational resources. List of supported resources:

*   `members`
    * `github_membership`
*   `organization_blocks`
    * `github_organization_block`
*   `organization_projects`
    * `github_organization_project`
*   `organization_webhooks`
    * `github_organization_webhook`
*   `repositories`
    * `github_branch_protection`
    * `github_repository`
    * `github_repository_collaborator`
    * `github_repository_deploy_key`
    * `github_repository_webhook`
*   `teams`
    * `github_team`
    * `github_team_membership`
    * `github_team_repository`
*   `user_ssh_keys`
    * `github_user_ssh_key`

Notes:
* Terraformer can't get webhook secrets from the GitHub API. If you use a secret token in any of your webhooks, running `terraform plan` will result in a change being detected:
=> `configuration.#: "1" => "0"` in tfstate only.
