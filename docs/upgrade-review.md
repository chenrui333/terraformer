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

The report has four lists that never mix:

| List | JSON | What it is | Example |
|---|---|---|---|
| **Planned** | `planned` | Actions that a plan confirms. | The plan deletes a VPC that the new output still has: `planned-destroy`, rule `still-imported`. |
| **Inferred** | `inferred` | Risks that only files show. The effects are guesses about applying the new configuration to the old state. | Both configurations have an `ami`, with another value: `changed-value`. |
| **Incomplete evidence** | `incomplete_evidence` | Files that are missing or that nobody can read. | You passed no plan for the folder `aws/subnet`: `not-planned`. |
| **Not comparable from files** | `unsupported` | Differences that files alone do not decide. | Both have the same security groups in another order: `form-only`. |

A plan is stronger evidence than files. `plan_coverage` counts the old resources that a plan
covers, and `without_plan` says for each risk how many of its resources no plan covers.
For the others, look at the planned list: the plan decides.

The report names a resource type, the path of an argument and the kind of change. It never has
a value, an ID, an address or the key of a map. Errors do not have them either.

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
| `changed-address` | The object has another address. The rule `shared-name` means that several objects share a name and got a suffix. The rule `module` means that only the module differs. |
| `possible-move` | A resource with the same type and ID has another address or folder. Names and rule numbers repeat under each parent, region or account, so it can be another object. Compare both first. |
| `changed-type` | The object has another type, for example `cloudflare_dns_record` instead of `cloudflare_record`, or `newrelic_synthetics_script_monitor` for a scripted monitor that 0.22.0 wrote as `newrelic_synthetics_monitor`. The rule `renamed` means that both are names of one type, such as `kubernetes_config_map` and `kubernetes_config_map_v1`. With the rule `same-name`, only the name of the resource says so, because state is missing. |
| `changed-id` | State has another ID for the same object. The ARN proves that it is the same, for types that their ARN identifies. An example is the AWS organization, which had the ID of an account in 0.20.0. |
| `changed-import-id` | The two `import` blocks for an address have different IDs. The rule `same-object` means that both states have the same object there, so only the form of the ID changed. The rule `other-object` means that they do not. |
| `changed-provider-source` | The new configuration takes the resource from another provider than the old state, for example from `hashicorp/google-beta` instead of `hashicorp/google`. |
| `changed-provider-alias` | The new configuration uses another `provider` block for the resource, which can be another account or region. |
| `changed-folder` | The new output is divided into folders in another way, so the object belongs to another state. Merged folders count too. |
| `address-collision` | The new output has another ID at an address of the old state. |
| `duplicate-owner` | Several resources manage one object. Keep the one with the rule `keep`, and none with the rule `wrong-service`. Without a rule, keep any one of them. An example is [AWS Organizations](aws.md#recover-organization-state) from 0.20.0 and earlier. |
| `several-owners` | Several old resources manage an object that the new output has once. The new configuration deletes it through the others. The rule `other-state` means that they are in several states, so the plan of one state does not show the others. The rule `wrong-service` means that some of them have the type of another service: keep the one with the type of the finding. |
| `repeated-identity` | Several resources have the same type and ID, but nothing proves that they are one object. |
| `wrong-service` | `docdb` or `neptune` of 0.21.0 and earlier wrote a database of another engine. Never destroy it: it is your real database. |
| `argument-removed` | The new configuration lacks an argument that the old one set. The rule `credential` means that imports leave it out now. The rule `rejected` means that the provider does not accept it next to another argument of the old configuration, such as `subnet_id` next to `primary_network_interface` of `aws_instance`. Terraform then refuses to plan the old configuration. The rule `changes-outside` means that the value can change without Terraform, such as `availability_zone` of `aws_db_instance` after a failover. The old configuration can then replace or move the object. In both cases, take it out of the old configuration too if you keep using that. |
| `argument-added` | The new configuration sets an argument that the old one did not, for example one that a new provider version requires. |
| `changed-value` | Both configurations have the argument, with another value. The live object can have changed since the old import. |
| `entries-removed` | Old state has [Heroku config vars](heroku.md#app-config-vars) that the new configuration does not list. The provider removes them from the live app. |
| `tainted`, `deposed` | Leftovers in old state that Terraform replaces or deletes with the next apply. |

The rule `forces-replacement` of `argument-removed` and `changed-value` means that the provider replaced
the object in a test of such a change. Some providers decide by the value, so check a plan. The schema of a provider does not say this. [A list](../internal/upgrade/replacements)
has what the provider plugins themselves answered. It counts only if the new configuration allows
only patch releases of the version that was asked, for example `~> 6.75.0`. An argument
without the rule can still replace the object. A binary for one provider knows only the list of that provider.

A `moved` block, a `removed` block with `destroy = false` in the folder that had the resource, or an `import` block with a literal
address and ID settles a change. The report only counts it under `declared`. A `moved` block can
name an instance, a resource, a module or another type, and blocks can follow each other. Between
types, the provider has to support the move. Otherwise Terraform refuses to plan. The block settles
only the move: a changed argument is still a finding, and `other-type` still needs a plan. `changed_state` counts matched resources with other attributes in
state. It is not a finding, because most of them come from normal changes and new provider versions.

### Not comparable from files

The review compares two literal values, and references such as `aws_vpc.main.id` if state has the ID.
These differences need a plan. Without one, the result is `incomplete`.

| Code | Meaning |
|---|---|
| `expression` | A variable, a function or the state of another folder decides the value. |
| `form-only` | The values differ only in their form: the order of a list or of blocks, a number written as text inside of a list or map, or spaces in JSON. Only the provider knows if that counts. |
| `credential-value` | The values differ for an argument that can hold a credential. The report says no more about it. |
| `other-syntax` | One configuration uses HCL and the other one JSON. |
| `other-type` | The new resource has another type with its own arguments, for example `cloudflare_dns_record` instead of `cloudflare_record`. Neither their names nor their values were compared, even if a `moved` block declares the change. |
| `provider-unclear` | Only one side says which provider a resource comes from, or two files disagree. |
| `import-id-form` | The ID of an `import` block is not the ID in the new state, nor a part of it. Some types need another ID to import. |
| `unclear-move` | `moved` blocks lead in a circle. |

### Find the resources behind a finding

```sh
jq '.findings[] | select(.number == 3) | .resources' addresses.json
jq '.gaps[] | select(.code == "not-planned") | .resources' addresses.json
```

`gaps` has the resources behind missing evidence, for example those that no plan covers.
Keep this file private. It has folder names and addresses, which can contain names
and parts of IDs, but no values. Numbers belong to one run.

## Use it in CI

With `--detailed-exitcode`:

| Exit | Meaning |
|---|---|
| 0 | No findings, and no evidence is known to be missing. |
| 1 | The command failed. There is no report. |
| 2 | There are findings. |
| 3 | Evidence is incomplete, or files cannot compare something and no plan covers it. There can be findings too. |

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

* Values are compared only between the two configurations, not with the live objects.
  Values of `provider`, `data` and `variable` blocks are not compared.
* Inside of a list or map, and for blocks that repeat, the report names only the argument.
* The command does not know provider schemas. It cannot tell if a provider clears an argument
  that is missing, except for Heroku config vars, which a test with the real provider covers.
* Tests compare the output of released versions with new output for
  [some services](../tests/providers/upgrade.py) of AWS, Cloudflare, Heroku, Kubernetes, New Relic, Opal
  and Vultr. Other services use the same rules, but nobody compared their old output.
* The Terraformer version is known only from `--outcome`. Otherwise it is reported as unknown.
* Equal IDs in different folders count as one object only if the ARN agrees.
* Types of providers that Terraformer does not support are counted without their name.

100,000 resources on each side with a plan need about 320 MiB, and 7 to 12 seconds on a GitHub
Linux runner. Without a plan the memory is about the same. `GOGC=100` is a little faster and needs 400 MiB.
