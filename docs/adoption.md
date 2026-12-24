# Review adoption against local state

`terraformer adopt` reads an [AWS inventory snapshot](inventory.md) and one or more **raw version 4** Terraform or OpenTofu state files. It prints to stdout. It does not contact a backend, run providers, change configuration, write state, or apply anything. `terraform show -json`, plans, encrypted files, and older state formats are not raw version 4 state.

```sh
terraformer adopt --inventory network.json --state app.tfstate --state shared.tfstate \
  --bind 1:aws:123456789012:us-east-1 --bind 2:aws:123456789012:us-east-1 \
  --format json
```

Use current, independently verified local copies of **all** relevant states. Supply each once. State numbers start at 1 in flag order. Without `--bind`, every comparable managed instance needs an AWS ARN matching the account, region, resource and service. An empty state needs a binding. A binding is your assertion that all comparable AWS resources in that file, **including every provider alias**, belong to the stated scope. Never bind a mixed-account or mixed-region state. A binding cannot override conflicting identity, provider, account or region information. Only `hashicorp/aws` from the Terraform and OpenTofu registries is recognized. Scan IAM separately with `global` in place of the region. Do not compare different partitions together.

Two snapshots with the same nonempty state lineage are rejected, even when their serial numbers differ. Choose the current snapshot rather than comparing backups as separate owners. State files without a lineage cannot be distinguished this way. If present, provider identity fields must agree with resource attributes and inventory scope. A binding never resolves conflicting identity evidence. IAM ARNs from different partitions cannot be combined; the global inventory itself does not record a partition.

## Reading the report

A single file may contain both IAM and regional resources. The command skips the opposite class and reports the count in `out_of_scope_instances`. Use separate global and regional inventories for the two reviews. OpenTofu provider `for_each` keys are preserved in each owner's `provider` field, separately from the resource key in `address`. Keys may vary across instances of one resource, but the provider source and alias must agree.

Human output is the default; JSON version 1 contains `findings` and `unsupported_instances`. `inventory_item` (`#` in text) is the one-based position within a type sorted by ID. The report identifies owners by state number, provider configuration and full address, including nested modules and count or for_each keys. It omits state attributes, outputs, private data, arbitrary evidence, and filenames. **Keep reports private**: addresses, instance keys, aliases and explicitly requested import IDs may identify infrastructure.

- `managed` and `unmanaged` mean one or zero active owners in the supplied states. This is not proof about omitted states, other IaC tools, or external controllers. Data sources are not owners. Default VPC, subnet and security group state resources count as owners of their underlying objects.
- `aws_rds_cluster_instance` counts as an owner of the DB instance identified by `dbi_resource_id`, not by its mutable display name. It cannot be moved to `aws_db_instance`.
- `duplicate_owners` needs manual investigation. Deposed instances are marked separately, never counted as active, and prevent adoption of that identity. Tainted instances still count as owners. Duplicate active addresses and invalid or repeated deposed keys at an address invalidate the state.
- `absent` means an active state object was not observed in a **complete collection of that type**. It is not an instruction to destroy or forget anything. `denied`, `incomplete`, `unavailable`, and `unsupported` do not establish absence. Unrecognized resource types are not matched; unsupported state instances are counted without exposing their data.
- `controller_or_external` and `unknown_ownership` require a separate ownership review. A matching state address does not override the reported ownership classification.

## Explicit review targets

No HCL is proposed by default. After verifying the destination configuration, its provider mapping, ownership and remote ID, attest the intended mapping with `--target NUMBER:ADDRESS=INVENTORY_ID` (repeatable):

```sh
terraformer adopt --inventory network.json --state app.tfstate \
  --bind 1:aws:123456789012:us-east-1 \
  --target '1:module.network.aws_vpc.main=vpc-12345678' \
  --target '1:module.network.aws_subnet.zone["blue"]=subnet-12345678'
```

Use only non-secret identifiers. No destination is inferred from tags, names, evidence or state order. Only complete, account-owned, explicitly targeted objects are eligible. Targets must be unused resource addresses in the selected state. For safety the command reserves the entire destination resource, not just one key. It accepts ASCII identifiers and literal integer or simple quoted keys, not expressions, interpolation or arbitrary escapes.

- An unmatched object can produce an `import` block for a VPC ID, subnet ID, security group ID, IAM role name or RDS cluster identifier. An `aws_db_instance` matches by immutable DB resource ID; the optional display name does not establish a current importer identifier, so no DB instance import is proposed.
- One matching active owner can produce a `moved` block only in that same state, for the same resource type, with no taint, deposed object or sibling instance at the source. No cross-state moves are proposed.

The reservation covers every module instance at the same configuration address, even a resource with zero instances. For example, `module.env[0].aws_vpc.main` also reserves `module.env.aws_vpc.main` and `module.env[1].aws_vpc.main`. Numeric keys are limited to 15 decimal digits.

When no block is safe, `withheld` explains why: `unverified_ownership_or_coverage`, `unproven_import_id`, `ambiguous_state_ownership`, `cross_state_move`, `tainted_source`, `different_resource_type`, or `source_has_siblings`. Invalid inputs or conflicting targets fail before any report is printed. An offline report cannot authenticate the files or verify live configuration. Review the corresponding configuration and a fresh plan before deciding whether to use a block.
