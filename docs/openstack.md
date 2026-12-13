### Use with OpenStack

Example:

```
 terraformer import openstack --resources=compute,networking --regions=RegionOne
```

For volumes, run `terraformer import openstack --resources=blockstorage --regions=RegionOne`.
Terraformer selects Cinder v3 first, then v2 or v1 only if the newer endpoint is
absent. It imports each volume by UUID under the matching Terraform resource
type. Use `--filter=blockstorage=<uuid>` to select a volume regardless of the
API version. A version-specific filter must match the selected version.

The `terraform-provider-openstack/openstack` provider removed the v1 and v2
volume resources in 3.0.0. For a legacy-only region, use a separate working
directory with its own `required_providers` configuration pinned to 1.54.1
and run `terraform init` there. Switching Terraform workspaces does not change
the provider version. Terraformer does not relabel legacy volumes as v3.
When switching an existing import to a v3 endpoint, reconcile ownership by
UUID before applying any changes.

List of supported OpenStack services:

*   `blockstorage`
    * `openstack_blockstorage_volume_v3`
    * `openstack_blockstorage_volume_v2` (legacy)
    * `openstack_blockstorage_volume_v1` (legacy)
*   `compute`
    * `openstack_compute_instance_v2`
*   `networking`
    * `openstack_networking_secgroup_v2`
    * `openstack_networking_secgroup_rule_v2`
