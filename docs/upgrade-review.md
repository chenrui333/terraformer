# Check an upgrade before you use new output

`terraformer upgrade-review` compares the output of an older Terraformer with a new
one. It shows what can change if you use the new configuration with the old state. It
reads the files that you name and nothing else: it does not run Terraform, use the
network, need credentials or change a file. The small
[`terraformer-review`](review-binary.md) build has it too.

No finding does not mean that nothing changes. The command never approves an apply.

## Compare two folders

1. Keep the old output as it is.
2. Import the same services into a **new, empty** folder.
3. Compare both:

```sh
umask 077
terraformer import aws --resources=vpc,rds --regions=us-east-1 --path-output=generated-new \
  --report=outcome.json --report-format=outcome
terraformer upgrade-review --old generated --new generated-new --outcome outcome.json \
  --private-report addresses.json --format markdown
```

| Flag | What it names |
|---|---|
| `--old`, `--new` | An output folder with its subfolders: configuration, `terraform.tfstate` and the output manifest. Name the same level of both trees, for example `generated` and `generated-new`. |
| `--old-state`, `--new-state` | A state file that is not in such a folder, for example from `terraform state pull`. Supply each state once. |
| `--outcome` | The [outcome](import-outcome.md) of the new import. It says why something was left out, and has the Terraformer version. |
| `--plan` | A plan as JSON, one for each new folder. See [Make the right plan](#make-the-right-plan). |
| `--private-report` | A new file with the addresses of each finding. The report itself has only numbers. |
| `--format` | `json`, `markdown` or `html`. |

All flags for input can be repeated. One old input and one new input, or a
plan, are required.

## Make the right plan

A plan answers the question only if it has the **new configuration** and the **old state**.
A plan inside of the new folder uses the new state and shows nothing. Do this for **each
folder** that has a state, every time in a fresh copy of the whole new output:

```sh
umask 077
cp -R generated-new plan-vpc
cp generated/aws/vpc/terraform.tfstate plan-vpc/aws/vpc/terraform.tfstate
cd plan-vpc/aws/vpc
terraform init
terraform plan -out=plan.bin
terraform show -json plan.bin > ../../../vpc-plan.json
```

* Start again with `cp -R generated-new plan-subnet` for `aws/subnet`, and so on. Then pass
  all plans: `--plan vpc-plan.json --plan subnet-plan.json`.
* Replace only the state of the folder that you plan. Connected folders read each other's
  state, for example `../vpc/terraform.tfstate`. The new configuration needs the new outputs in it.
* If the old output has no such folder, delete the new state from the copy. The plan then
  shows what Terraform would create.
* If a bucket has the old state, save it with `terraform state pull` and use that copy.
  Remove the `backend` block from the copied configuration, so that the plan does not use
  the real state.
* Name the plan file in `terraform show -json plan.bin`. Without it, the command writes the
  state instead of the plan, and the review refuses the file.
* Do not use `-target` or `-refresh-only`. Such a plan does not cover the folder.
* OpenTofu works the same way with `tofu`. Use the program that you will apply with: the two
  differ, for example in what a `removed` block does.
* `terraform plan` needs credentials and reads from the provider. Plans contain secrets.
  Delete the copies afterwards. Never run `apply` in one.

The review checks each plan. It must have exactly the resources of one new folder, and start
from the old state. Objects that changed or disappeared since the old import are no problem: the
plan says what its refresh found. Otherwise the report says `not-planned`, `plan-mismatch` or
`plan-other-state`, and the evidence is incomplete.

## Read the report

The report has two lists that never mix:

* **Planned** comes only from the plan. It says what Terraform or OpenTofu would do.
* **Inferred** comes only from files. Its effects are guesses about applying the new
  configuration to the old state.

| Effect | Meaning |
|---|---|
| `destroy` | The object can be deleted. |
| `replace` | It can be deleted and created again, or another object can be changed instead. |
| `update` | It can be changed in place. |
| `create` | Terraform creates an object. |
| `unknown` | Only the provider or a plan can tell. |
| `none` | The remote object stays as it is. |

`references` counts how often the same folder refers to the resources of a finding.

### Planned findings

| Code | Meaning |
|---|---|
| `planned-destroy` | The plan deletes an object. The rule `still-imported` means that the new output still has the same object, so it exists and is in use. Add a `moved` block if only its address changed. |
| `planned-replace` | The plan deletes an object and creates it again. The argument is the one that forces it. |
| `planned-update` | The plan changes an object. The rule `state-only` means that only settings in state change, such as `timeouts` or `skip_final_snapshot` without a value, and nothing live. Tests prove this for four AWS types. For others, the rule `timeouts-only` means that only `timeouts` change: usually nothing live changes, but the provider can still send an update. |
| `planned-argument` | The update clears an argument that state has. |
| `planned-entries` | The update removes some entries of a map, such as config vars or tags. |
| `planned-create` | The plan creates an object. If it exists already, import it instead. |
| `planned-forget` | The plan stops managing an object without deleting it. |
| `planned-move` | The plan moves state to another address. |
| `already-gone` | The refresh found that the object no longer exists. Nothing is left to delete. If the new output still has the object, the report says `plan-misses-object` instead. |

### Inferred findings

| Code | Meaning |
|---|---|
| `new-object` | Only the new output has the object, for example because the older release missed it. With the old state, Terraform would try to create it a second time. Import it, or leave it out. |
| `new-address` | Only the new configuration has the address, and the state of the old folder is missing. The object can be new or can have had another address. |
| `omitted` | The new output does not have an object of the old state. The rule `credential` means that current rules leave it out. `possible_reason` comes from `--outcome`, which has reasons for a type and not for each object. |
| `removed-block` | A `removed` block in the new configuration does not say `destroy = false`. Terraform then deletes the object. OpenTofu keeps it. |
| `address-missing` | The new configuration lacks the address, and without the new state nobody can tell if the object moved. |
| `removed-integration` | Terraformer no longer imports the type, for example `aws_sagemaker_device_fleet`. |
| `changed-address` | The object has another address. The rule `shared-name` means that several objects share a name and got a suffix. |
| `possible-move` | A resource with the same type and ID has another address or folder. Names and rule numbers repeat under each parent, region or account, so it can be another object. Compare both first. |
| `changed-type` | The object has another type, for example `cloudflare_dns_record` instead of `cloudflare_record`. |
| `changed-folder` | The new output is divided into folders in another way, so the object belongs to another state. Merged folders count too. |
| `address-collision` | The new output has another ID at an address of the old state. |
| `duplicate-owner` | Several resources manage one object. Keep the one with the rule `keep`, and none with the rule `wrong-service`. Without a rule, keep any one of them. An example is [AWS Organizations](aws.md#recover-organization-state) from 0.20.0 and earlier. |
| `repeated-identity` | Several resources have the same type and ID, but nothing proves that they are one object. |
| `wrong-service` | `docdb` or `neptune` of 0.21.0 and earlier wrote a database of another engine. Never destroy it: it is your real database. |
| `argument-removed` | The new configuration lacks an argument that the old one set. The rule `credential` means that imports leave it out now. The rule `rejected` means that the provider does not accept it next to another argument of the old configuration, such as `subnet_id` next to `primary_network_interface` of `aws_instance`. Terraform then refuses to plan the old configuration. The rule `changes-outside` means that the value can change without Terraform, such as `availability_zone` of `aws_db_instance` after a failover. The old configuration can then replace or move the object. In both cases, take it out of the old configuration too if you keep using that. |
| `argument-added` | The new configuration sets an argument that the old one did not, for example one that a new provider version requires. |
| `entries-removed` | Old state has [Heroku config vars](heroku.md#app-config-vars) that the new configuration does not list. The provider removes them from the live app. |
| `tainted`, `deposed` | Leftovers in old state that Terraform replaces or deletes with the next apply. |

A `moved` block, a `removed` block with `destroy = false` in the folder that had the resource, or an `import` block with a literal
address and ID settles a change. The report only counts it under `declared`. It cannot check the
ID of an `import` block. A plan can. `changed_state` counts matched resources with other attributes in
state. It is not a finding, because most of them come from normal changes and new provider versions.

### Find the resources behind a finding

```sh
jq '.findings[] | select(.number == 3) | .resources' addresses.json
```

Keep this file private. It has folder names and addresses, which can contain names
and parts of IDs, but no values. Numbers belong to one run.

## Use it in CI

With `--detailed-exitcode`:

| Exit | Meaning |
|---|---|
| 0 | No findings, and no evidence is known to be missing. |
| 1 | The command failed. There is no report. |
| 2 | There are findings. |
| 3 | Evidence is incomplete. There can be findings too. |

Without the flag, a finished report exits 0. The JSON report follows
[`upgrade-review-v1.schema.json`](schemas/upgrade-review-v1.schema.json). Later releases
can add properties and codes. This job passes only if all evidence is
complete and no plan deletes or replaces something:

```sh
terraformer-review upgrade-review --old before --new after --plan plan.json > review.json
jq -e '.result != "incomplete" and .planned != null and all(.planned.findings[]; .effect != "destroy" and .effect != "replace")' review.json
```

## Incomplete evidence

A file that cannot be understood does not stop the review. The report lists the gap, and the
result is `incomplete`.

| Code | Meaning |
|---|---|
| `not-supplied`, `empty-folder`, `unreadable-folder`, `linked-file` | There is nothing to read, or it cannot be read. Links to files are not followed. |
| `interrupted-publication` | An import stopped while it wrote the folder. Run `terraformer recover` first. |
| `ignored-state` | A folder has a state file with another name. Name it with `--old-state` or `--new-state`. |
| `unreadable-state` | State is damaged, encrypted, cut off or not version 4. |
| `state-missing` | Configuration has no state, for example because a bucket has it. |
| `configuration-missing` | State has objects without configuration, so arguments cannot be compared. |
| `unreadable-configuration` | A configuration file is damaged, cut off or has an unusual form. |
| `undecided-configuration` | Variables, functions, conditions, dynamic blocks, `count`, `for_each`, override files or unknown blocks decide what exists. |
| `modules-not-read` | The configuration calls modules. |
| `repeated-address`, `ambiguous-address` | One address has two blocks, or fits several folders. |
| `no-identity`, `ambiguous-identity`, `address-only` | Objects have no ID, or the same one, or no state, so nothing proves which is which. |
| `unreadable-manifest`, `missing-file` | The output manifest is damaged or lists a file that is gone. |
| `unreadable-outcome`, `incomplete-import` | The outcome cannot be read, or says that the new import left something out. For skips that you expect, import with `--strict` and [`--strict-accept`](import-outcome.md). They no longer count here then. |
| `unreadable-plan`, `incomplete-plan`, `unknown-plan-action` | The file is not a plan, the plan is not finished, or it has an unknown action. |
| `not-planned`, `plan-mismatch` | A new folder has no plan, or a plan does not have exactly the resources of a new folder. |
| `plan-misses-object` | The refresh of a plan did not find an object that the new output still has. The plan can have used another account or region. |
| `plan-other-state` | No plan started from an old state, or a plan has other resources in its state. |

## Limits

* Changed values, also of `provider` blocks, are not compared. Only a plan shows them.
* The command does not know provider schemas. It cannot tell if a provider clears an argument
  that is missing, except for Heroku config vars, which a test with the real provider covers.
* Tests compare real output of 0.21.0 with new output for some services of AWS, Cloudflare,
  Heroku, Kubernetes, Opal and Vultr. Other services use the same rules, but nobody
  compared their old output.
* The Terraformer version is known only from `--outcome`. Otherwise it is reported as unknown.
* Equal IDs in different folders count as one object only if the ARN agrees.
* Types of providers that Terraformer does not support are counted without their name.

100,000 resources on each side with a plan need about 340 MiB and four seconds on an Apple M-series
machine.
