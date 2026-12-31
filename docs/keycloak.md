### Use with Keycloak

Example:

```
 export KEYCLOAK_URL=https://foo.bar.localdomain
 export KEYCLOAK_BASE_PATH=/auth # Only users of the legacy Wildfly distribution will need to set this.
 export KEYCLOAK_CLIENT_ID=[KEYCLOAK_CLIENT_ID]
 export KEYCLOAK_CLIENT_SECRET=[KEYCLOAK_CLIENT_SECRET]
 export RED_HAT_SSO=1 # Only users of the RH-SSO distribution will need to set this.

 terraformer import keycloak --resources=realms
 terraformer import keycloak --resources=realms --targets realmA,realmB
```

Use `--targets` to limit discovery to specific realms. A resource filter does
not constrain the realm API calls. Protect generated plans, configuration and
state as sensitive, including authentication settings. Terraformer leaves
`client_secret` out of its output. The argument is optional and computed, so
omitting it keeps the existing secret, but a later Terraform refresh reads it
into state again.

A realm without a known SSL policy is skipped as `unsupported`. The provider would
set its default `external`, which can be weaker, and it refuses to update a realm
with an empty policy. The other objects of the realm are still imported.

Objects that Keycloak creates with every realm are skipped unless you select
them by exact ID: the `account`, `account-console`, `admin-cli`, `broker`,
`realm-management` and `security-admin-console` clients (and `*-realm` clients
in `master`), the default client scopes, the `offline_access`,
`uma_authorization` and `default-roles-*` roles, and built-in authentication
flows. For example, use `--filter=openid_client=CLIENT_UUID`. Only some Keycloak
versions create the `basic`, `organization` and `service_account` client scopes.
If one of them does not have the description that Keycloak gives it, it can be
yours. It is skipped too, but counted as `operator-input`, so `--strict` refuses
the import until you select it by ID or accept the code. Select objects
that an existing state already manages before replacing that state. Default
groups are imported only when the realm has some.

Subgroups require Keycloak's group search, which Terraformer uses to read whole
group trees. Users are read in pages of 100.

Terraformer skips legacy script-based OIDC mappers: `keycloak/keycloak` 5.11.0
has no `keycloak_openid_script_protocol_mapper` resource. Regenerate old plans
without this mapper or its filters. Reconcile existing state with the original
provider before switching; do not rename the type to a generic mapper.

LDAP mappers of a type that is not listed below, such as
`certificate-ldap-mapper`, are skipped and counted as `unsupported`
`keycloak_ldap_custom_mapper` objects in the
[import outcome](import-outcome.md). Write them by hand.

Client OIDC mappers use `realm/client/client_uuid/mapper_uuid` for Terraform
import, and LDAP mappers use `realm/federation_uuid/mapper_uuid`. Refresh uses
the mapper UUID and parent attributes. Review built-in authentication flows
before applying; they are not freely editable like custom flows.

For a single role, use `--targets=myrealm --filter='Name=id;Value=ROLE_UUID'`.
Terraform imports roles as `realm/role_uuid`; Terraformer filters by the role
UUID. When a realm, client or composite member is outside the selected role
inventory, the role keeps that object's ID instead of a Terraform reference.
When refresh returns both `realm_id` and `realm_internal_id`, generated HCL
uses `realm_id` only. The provider accepts only one selector at a time.

Resource types emitted by `realms` with `keycloak/keycloak` 5.11.0:

- `realms`
  - `keycloak_authentication_execution`
  - `keycloak_authentication_execution_config`
  - `keycloak_authentication_flow`
  - `keycloak_authentication_subflow`
  - `keycloak_default_groups`
  - `keycloak_group`
  - `keycloak_group_memberships`
  - `keycloak_group_roles`
  - `keycloak_ldap_full_name_mapper`
  - `keycloak_ldap_group_mapper`
  - `keycloak_ldap_hardcoded_attribute_mapper`
  - `keycloak_ldap_hardcoded_group_mapper`
  - `keycloak_ldap_hardcoded_role_mapper`
  - `keycloak_ldap_msad_lds_user_account_control_mapper`
  - `keycloak_ldap_msad_user_account_control_mapper`
  - `keycloak_ldap_role_mapper`
  - `keycloak_ldap_user_attribute_mapper`
  - `keycloak_ldap_user_federation`
  - `keycloak_openid_audience_protocol_mapper`
  - `keycloak_openid_audience_resolve_protocol_mapper`
  - `keycloak_openid_client`
  - `keycloak_openid_client_default_scopes`
  - `keycloak_openid_client_optional_scopes`
  - `keycloak_openid_client_scope`
  - `keycloak_openid_client_service_account_role`
  - `keycloak_openid_full_name_protocol_mapper`
  - `keycloak_openid_group_membership_protocol_mapper`
  - `keycloak_openid_hardcoded_claim_protocol_mapper`
  - `keycloak_openid_hardcoded_role_protocol_mapper`
  - `keycloak_openid_sub_protocol_mapper`
  - `keycloak_openid_user_attribute_protocol_mapper`
  - `keycloak_openid_user_client_role_protocol_mapper`
  - `keycloak_openid_user_property_protocol_mapper`
  - `keycloak_openid_user_realm_role_protocol_mapper`
  - `keycloak_openid_user_session_note_protocol_mapper`
  - `keycloak_realm`
  - `keycloak_required_action`
  - `keycloak_role`
  - `keycloak_user`
