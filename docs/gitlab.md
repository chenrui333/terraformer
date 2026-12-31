### Use with GitLab

Set `GITLAB_TOKEN` in the environment and pass a group ID or full group path.
For a self-managed instance, pass `--base-url` for discovery and refresh and set
`GITLAB_BASE_URL` to the same API URL when using the generated Terraform.

```shell
./terraformer import gitlab --group=team/subgroup --resources=projects
./terraformer import gitlab --group=team --include-subgroups --resources=groups,projects
./terraformer import gitlab --group=42 --resources=groups --base-url=https://gitlab.example.com/api/v4/
```

List of supported resources:

* `groups`
  * `gitlab_group`
  * `gitlab_group_membership`
* `projects`
  * `gitlab_branch_protection`
  * `gitlab_project`
  * `gitlab_project_membership`
  * `gitlab_tag_protection`

With `gitlabhq/gitlab` 19.6.0, groups and projects use numeric IDs. Direct
memberships use `parent_id:user_id`; project protections use `project_id:name`,
including literal wildcards and slashes. Terraformer excludes projects
shared into the group and branch protections inherited from a parent group. Child
names containing literal escape sequences such as `-002F-` are disambiguated
from names containing punctuation. Compare addresses by ID before moving state.

#### Subgroups

By default, Terraformer imports only the group you name. If it has subgroups,
the import says how many it leaves out, and `--strict` refuses it. Choose one:

* `--include-subgroups` imports all subgroups at every level, and their projects,
  into the same output. Every project needs at least five requests, so a large
  tree takes long and can reach the rate limit of GitLab. Terraformer then waits
  as long as GitLab asks, and fails if a limit without a reset time asks for more
  than 2 minutes.
* `--include-subgroups=false` leaves them out on purpose. Nothing is reported.

If you already import a subgroup on its own, do not import it again with its
parent: two states would manage the same objects. Terraformer refuses paths such
as `--group=team,team/sub`, but it cannot see this for numeric IDs or for an
earlier import. Addresses start with the ID of the group or project, so they stay
unique, and existing addresses do not change.

Terraformer does not query CI/CD variables. The provider reads non-hidden
values (even masked values) into state, and hidden values cannot be recovered.
Neither `gitlab_group_variable` nor `gitlab_project_variable` can be managed
from metadata alone. `gitlab_project_value` was a documentation error, not a
resource alias. Terraformer also removes runner registration tokens from its
output; a later Terraform refresh can retrieve them again.

Regenerate older plans in a new directory. Reconcile any existing variable,
shared project or inherited protection state before applying so omissions do
not cause deletions. Protect old plans, HCL and state as secrets, remove
unneeded copies securely and rotate any exposed credentials.
