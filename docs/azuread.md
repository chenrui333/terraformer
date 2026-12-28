### Use with Azure Active Directory

Example:

```
$ export ARM_TENANT_ID=<TENANT_ID>
$ export ARM_CLIENT_ID=<CLIENT_ID>
$ export ARM_CLIENT_SECRET=<CLIENT_SECRET>
$ terraformer import azuread --resources=user,application
```

Use Microsoft Graph resource paths for import IDs and ID filters with [AzureAD 3.10.0](https://registry.terraform.io/providers/hashicorp/azuread/3.10.0/docs):

| Selector | ID |
| --- | --- |
| `application` | `/applications/<object-id>` |
| `group` | `/groups/<object-id>` |
| `user` | `/users/<object-id>` |
| `service_principal` | `/servicePrincipals/<object-id>` |
| `app_role_assignment` | `/servicePrincipals/<resource-object-id>/appRoleAssignedTo/<assignment-id>` |

For example, use `--filter=group=/groups/<object-id>`. For service principals use the [provider's Graph path](https://github.com/hashicorp/terraform-provider-azuread/blob/v3.10.0/vendor/github.com/hashicorp/go-azure-sdk/microsoft-graph/common-types/stable/id_serviceprincipal.go#L86), not a bare object ID or application client ID. App role discovery covers service-principal grantees only. The parent ID identifies the **resource** service principal, not the grantee; the final segment identifies the assignment, not the role.

Set `ARM_ENVIRONMENT` for a national cloud: `usgovernmentl4`, `usgovernmentl5` or `china`. The default is `global`. Terraformer and the provider then read the same cloud. Unset `ARM_METADATA_HOSTNAME`: Terraformer refuses it, because the provider could then read another cloud.

Keep older plans as backups and regenerate them in a new directory with current IDs. Reconcile addresses and state separately: application and user labels now include object IDs to distinguish equal display names, and assignment labels use the new path. Terraformer cannot recover user passwords or application secrets.

List of supported AzureAD services:

*   `app_role_assignment`
    * `azuread_app_role_assignment`
*   `application`
    * `azuread_application`
*   `group`
    * `azuread_group`
*   `service_principal`
    * `azuread_service_principal`
*   `user`
    * `azuread_user`
