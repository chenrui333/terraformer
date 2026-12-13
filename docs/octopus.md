### Use with Octopus Deploy

Use the [Octopus Deploy provider](https://registry.terraform.io/providers/OctopusDeploy/octopusdeploy/1.22.2/docs)
in a clean directory. Put the following in `versions.tf` and run `terraform init`:

```hcl
terraform {
  required_providers {
    octopusdeploy = {
      source  = "OctopusDeploy/octopusdeploy"
      version = "1.22.2"
    }
  }
}
```

Terraformer discovers resources in the server's **default space**. Set
`OCTOPUS_CLI_SERVER` to the server URL and supply `OCTOPUS_CLI_API_KEY` through
secure environment configuration. Generated provider configuration includes the
address, not the API key. Set `OCTOPUS_APIKEY` to the same credential for Terraform.

```sh
terraformer import octopusdeploy --resources=environments,projectgroups,tagsets
```

Run `terraform init` in `generated/octopusdeploy` after import, then run
`terraform validate` and review `terraform plan` there. Use a new output
directory rather than overwriting an existing configuration or state.

#### Import scope

| Service | Terraform resource | Boundaries |
| --- | --- | --- |
| `environments` | `octopusdeploy_environment` | Preserves guided failure and dynamic infrastructure settings. |
| `libraryvariablesets` | `octopusdeploy_library_variable_set` | Set definitions, not the variables or script modules. Skips sensitive template defaults. |
| `lifecycles` | `octopusdeploy_lifecycle` | Requires Octopus Server 2025.3 or newer for strategy-based retention. Only `Count` takes a unit and quantity. |
| `projects` | `octopusdeploy_project` | Database-backed projects only. Skips missing lifecycle/group IDs and templates with missing or sensitive defaults. Does not adopt separate deployment processes, versioning strategies or automatic release creation. |
| `projectgroups` | `octopusdeploy_project_group` | Group metadata, not project membership. |
| `projecttriggers` | `octopusdeploy_project_deployment_target_trigger` | Enabled auto-deploy triggers with machine filters, supported events, a project ID and no description. The provider cannot preserve disabled status or a description on update. |
| `tagsets` | `octopusdeploy_tag_set` | Tag sets only, not individual tags. |

**Removed service keys:** `accounts` and `feeds` previously targeted generic
`octopusdeploy_account` and `octopusdeploy_feed` resources that do not exist in
either Labs 0.43.3 or Octopus Deploy 1.22.2. Choose the appropriate type-specific
resource manually and supply required credentials securely. `certificates` cannot
recover required `certificate_data` from the [provider read](https://github.com/OctopusDeploy/terraform-provider-octopusdeploy/blob/v1.22.2/octopusdeploy_framework/resource_certificate.go#L211).
Do not replace previously managed resources with an incomplete export.

#### Migrating from OctopusDeployLabs

Terraformer does not migrate existing state. Regenerate old Terraformer plans.
For existing Terraform configurations, back up state, configuration and lock files
securely and rehearse on an isolated local copy with no live backend.

1. Inventory **all** resources using the old source. Follow the
   [publisher migration guide](https://github.com/OctopusDeploy/terraform-provider-octopusdeploy/blob/v1.22.2/docs/guides/moving-from-octopus-deploy-labs-namespace.md)
   to change the source and version, run `terraform init -upgrade`, and use
   `terraform state replace-provider OctopusDeployLabs/octopusdeploy OctopusDeploy/octopusdeploy`
   on the copy only after reviewing compatibility.
2. Changing the address does not migrate schemas. Replace old lifecycle and phase
   `release_retention_policy` and `tentacle_retention_policy` blocks using the
   [retention migration guide](https://github.com/OctopusDeploy/terraform-provider-octopusdeploy/blob/v1.22.2/docs/guides/migration-guide-v1.3.12.md).
   Use `is_discrete_channel_release`, not both channel aliases. Review
   [separate process ownership](https://github.com/OctopusDeploy/terraform-provider-octopusdeploy/blob/v1.22.2/docs/guides/migration-guide-v1.0.0.md)
   and keep version-controlled projects under their existing management.
3. When adopting regenerated output, reconcile trigger addresses by remote ID:
   labels now use the trigger ID instead of the project-local display name. Use
   Terraform `moved` blocks for verified renames. Do not import a second owner.
4. Run `terraform validate` and review a normal `terraform plan`. Stop on any
   unexpected changes, especially removals, replacements or lost retention settings.
