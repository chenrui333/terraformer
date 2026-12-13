### Use with [Xen Orchestra](https://xen-orchestra.com/)

In a clean working directory, create `versions.tf` for
[vatesfr/xenorchestra 0.42.0](https://registry.terraform.io/providers/vatesfr/xenorchestra/0.42.0/docs):

```hcl
terraform {
  required_providers {
    xenorchestra = {
      source  = "vatesfr/xenorchestra"
      version = "0.42.0"
    }
  }
}
```

Run `terraform init` there. Use only one publisher and version in this directory.
Set `XOA_URL` to the server origin (for example, `wss://xo.example.com`).
Supply `XOA_USER` and `XOA_PASSWORD` through the environment, not shell history.
Unset `XOA_TOKEN`: discovery supports only password authentication and must use
the same identity as refresh. The generated `provider.tf` includes the URL but
not the username or password. Keep the credentials available to Terraform.

**Authentication side effect:** the [Vates SDK](https://github.com/vatesfr/xenorchestra-go-sdk/blob/v1.23.0/client/client.go#L287-L298)
calls `token.create` after password sign-in, including during provider configuration.
Do not run this workflow where issuing a token is prohibited.

```sh
terraformer import xenorchestra --resources=acl,resource_set
```

After import, run `terraform init` in **each generated configuration directory**,
then run `terraform validate` and review `terraform plan` there. The initial
installation in the import directory does not initialize the generated directories.

Both services use the original Xen Orchestra ID, not a display name:

* `acl` → [`xenorchestra_acl`](https://github.com/vatesfr/terraform-provider-xenorchestra/blob/v0.42.0/xoa/resource_xenorchestra_acl.go).
  Requires a subject, an object and the action `admin`, `operator` or `viewer`.
* `resource_set` → [`xenorchestra_resource_set`](https://github.com/vatesfr/terraform-provider-xenorchestra/blob/v0.42.0/xoa/resource_xenorchestra_resource_set.go).
  Requires a name and at least one nonzero CPU, memory or disk limit. The provider
  drops zero totals on read but requires a `limit` block. Check for any limits
  outside these three types before adopting a set.

Terraformer skips entries missing an ID or these required fields.

#### Existing terra-farm state

Terraformer does not migrate existing state. For the two resource types above,
the resource schemas match between `terra-farm/xenorchestra` 0.26.1 and
`vatesfr/xenorchestra` 0.42.0. Do not assume this for other versions or resources.

1. Back up configuration, lock file and state securely. Rehearse on an isolated
   local copy, not against the live backend. Check `terraform providers` for
   other resources or modules using the old address.
2. Update `required_providers` to `vatesfr/xenorchestra` and pin `0.42.0`.
   For a state containing only verified resources, run
   `terraform state replace-provider terra-farm/xenorchestra vatesfr/xenorchestra`
   on the copy, then `terraform init -upgrade` and `terraform validate`.
3. Review a normal `terraform plan` with the original server and identity.
   Stop on replacements, changed permissions, missing objects or changed limits.
   Do not import the same objects into a second managed state.
