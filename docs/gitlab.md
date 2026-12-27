### Use with GitLab

Set `GITLAB_TOKEN` in the environment and pass a group ID or full group path.
For a self-managed instance, pass `--base-url` for discovery and refresh and set
`GITLAB_BASE_URL` to the same API URL when using the generated Terraform.

```shell
./terraformer import gitlab --group=team/subgroup --resources=projects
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
including literal wildcards and slashes. Terraformer imports the group you name, not its
subgroups or their projects; run it once for each subgroup. It excludes projects
shared into the group and branch protections inherited from a parent group. Child
names containing literal escape sequences such as `-002F-` are disambiguated
from names containing punctuation. Compare addresses by ID before moving state.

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
