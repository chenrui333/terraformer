### Use with Vault

Use the [HashiCorp Vault provider](https://registry.terraform.io/providers/hashicorp/vault/5.14.0/docs) (target: 5.14.0). Supply `VAULT_ADDR` and a short-lived, read-only `VAULT_TOKEN` in the environment. Set `VAULT_NAMESPACE` explicitly for a non-root namespace. Use a separate output directory per address and namespace. Terraformer uses the supplied token for discovery and refresh, without requesting a child token. Allow token self-lookup, mount or auth listing, and list/read access to the selected paths. Configure the same trusted environment separately when running Terraform.

Generated provider blocks also disable child-token creation and namespace
inference. The token and address are not copied to the output. Use a
short-lived, least-privilege token for every plan and do not share plan files.
Unset `TERRAFORM_VAULT_NAMESPACE_IMPORT` for imports and plans: the provider
would append that namespace to `VAULT_NAMESPACE` during refresh, while
discovery would still see the original namespace. Terraformer rejects this
override and saved resources with a separate namespace.
Set `VAULT_ADDR` directly to the trusted endpoint. Leave `VAULT_AGENT_ADDR`
unset and `VAULT_SRV_LOOKUP` disabled so the provider cannot substitute a
different endpoint. Set `VAULT_DISABLE_REDIRECTS=true` to disallow redirects.

```sh
terraformer import vault --resources=policy --filter=policy=apps:operators
terraformer import vault --resources=pki_secret_backend,pki_secret_backend_role \
  --filter=pki_secret_backend=team/pki \
  --filter=pki_secret_backend_role=team/pki/roles/web
terraformer import vault --resources=ad_secret_backend_role \
  --filter=ad_secret_role=directory/roles/app
```

#### Ownership and migration from v0.13.20

- Back up existing configuration and state independently. Regenerate plans in a fresh directory; do not rename obsolete resource types in saved plans. Reconcile by full mount path and remote ID, including any new `tfer--vaultid-` labels for nested paths, ambiguous joins and unsafe characters. Ensure exactly one state owns each mount before applying anything. Destroying a mount can delete its secrets.
- `mount` imports user-managed secret engine mounts, not their contents. Selected `*_secret_backend` groups take precedence over `mount` for the entire engine type, even when filtered. `ad_secret_backend`, `pki_secret_backend` and `rabbitmq_secret_backend` now select **only** `vault_mount`. There is no `vault_pki_secret_backend`; the AD bind password and RabbitMQ connection settings cannot be recovered. Do not combine these mounts with separate configuration resources that already own them.
- Mount IDs are paths without the trailing slash. Secret role IDs are `<mount>/roles/<name>`. `ad_secret_backend_role` emits `vault_ad_secret_role` for existing AD mounts; the provider deprecates it in favor of LDAP static roles. This does not migrate AD to LDAP. Filters accept the selector or managed type, with or without `vault_`.
- Auth backends use the mount path without `auth/`. Auth role IDs are `auth/<mount>/role/<name>` except `auth/token/roles/<name>`. LDAP user and group IDs use `auth/<mount>/users/<user>` and `auth/<mount>/groups/<group>`. Okta groups use `<mount>/<group>`; the parent omits inline memberships. Nested Okta group and AliCloud role mounts are skipped because the provider cannot parse their IDs.
- System mounts and reserved or default policies are skipped. `generic_secret` is no longer imported because its required `data_json` would export KV values. `cert_auth_backend_role` and `okta_auth_backend_user` have no provider importer. See [unsupported resources](../providers/vault/unsupported_resources.json).
- Protect old plans, logs and state as secrets; securely remove obsolete copies and rotate exposed credentials. Never put credentials in filters. AppRole login IDs are omitted. Terraformer skips credential-bearing configurations such as AWS access keys or Nomad client key pairs with a message, and stops if you selected one by exact ID; select `mount` instead of the engine-specific group. Provider refresh cannot recover write-only settings. Review all generated policies, identity mappings, sensitive identifiers and omitted credentials before planning.

#### Read boundaries

- Use `mount` for secret engine metadata. Reads use `sys/mounts` and `sys/mounts/<path>`, not KV data, credential issuance or engine connection configuration. A secret mount at `team` and an auth mount at `auth/team` are independent; two backends cannot own the same auth mount.
- Auth backends retain effective `tune` settings in state only. Vault does not distinguish inherited defaults from explicit tuning, and the provider disallows overlapping `tune` and top-level token settings. Review any custom tuning before taking ownership.
- A role selector reads the mount index and lists definitions under matching mounts. An exact role ID narrows the collection requests. The provider also reads `auth/<mount>/role/<name>/role-id` for AppRole. Terraformer omits this login ID from output, but subsequent Terraform or OpenTofu refreshes can put it back in state. Protect that state accordingly.
- `identity_entity` and `identity_group` use the object's ID. Each keeps its own policies and members, so do not also create the separate `vault_identity_*_policies` or `*_member_*` resources for it. Entities that Vault named during a login (`entity_` plus eight hex digits) are skipped unless selected by ID. Logins maintain the members of external groups, so those members are left out of configuration. Aliases, OIDC clients and MFA methods are not imported.
- ACL policy documents and IAM role policies preserve literal Terraform template markers. If a policy disappears between listing and refresh, regenerate the import rather than publishing an empty policy. Invalid paths such as `..` segments, doubled slashes and percent-encoded paths are rejected, not normalized into another endpoint. LDAP user and group names may contain `\`, `#`, `?` and `%`, as in `DOMAIN\ops`; these are read literally.

#### Supported selectors

Nested entries show the managed type without the `vault_` prefix.

* `ad_secret_backend`
    * `mount`
* `ad_secret_backend_role`
    * `ad_secret_role`
* `alicloud_auth_backend_role`
    * `alicloud_auth_backend_role`
* `approle_auth_backend_role`
    * `approle_auth_backend_role`
* `aws_auth_backend_role`
    * `aws_auth_backend_role`
* `aws_secret_backend`
    * `aws_secret_backend`
* `aws_secret_backend_role`
    * `aws_secret_backend_role`
* `azure_auth_backend_role`
    * `azure_auth_backend_role`
* `azure_secret_backend`
    * `azure_secret_backend`
* `azure_secret_backend_role`
    * `azure_secret_backend_role`
* `consul_secret_backend`
    * `consul_secret_backend`
* `consul_secret_backend_role`
    * `consul_secret_backend_role`
* `database_secret_backend_role`
    * `database_secret_backend_role`
* `gcp_auth_backend`
    * `gcp_auth_backend`
* `gcp_auth_backend_role`
    * `gcp_auth_backend_role`
* `gcp_secret_backend`
    * `gcp_secret_backend`
* `github_auth_backend`
    * `github_auth_backend`
* `identity_entity`
    * `identity_entity`
* `identity_group`
    * `identity_group`
* `jwt_auth_backend`
    * `jwt_auth_backend`
* `jwt_auth_backend_role`
    * `jwt_auth_backend_role`
* `kubernetes_auth_backend_role`
    * `kubernetes_auth_backend_role`
* `ldap_auth_backend`
    * `ldap_auth_backend`
* `ldap_auth_backend_group`
    * `ldap_auth_backend_group`
* `ldap_auth_backend_user`
    * `ldap_auth_backend_user`
* `mount`
    * `mount`
* `nomad_secret_backend`
    * `nomad_secret_backend`
* `okta_auth_backend`
    * `okta_auth_backend`
* `okta_auth_backend_group`
    * `okta_auth_backend_group`
* `pki_secret_backend`
    * `mount`
* `pki_secret_backend_role`
    * `pki_secret_backend_role`
* `policy`
    * `policy`
* `rabbitmq_secret_backend`
    * `mount`
* `rabbitmq_secret_backend_role`
    * `rabbitmq_secret_backend_role`
* `ssh_secret_backend_role`
    * `ssh_secret_backend_role`
* `terraform_cloud_secret_backend`
    * `terraform_cloud_secret_backend`
* `token_auth_backend_role`
    * `token_auth_backend_role`
