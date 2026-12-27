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
| `--old`, `--new` | An output folder with its subfolders: configuration, `terraform.tfstate` and the output manifest. |
| `--old-state`, `--new-state` | A state file that is not in such a folder, for example from `terraform state pull`. Supply each state once. |
| `--outcome` | The [outcome](import-outcome.md) of the new import. It says why something was left out, and has the Terraformer version. |
| `--plan` | A plan as JSON: `terraform plan -out=plan.bin`, then `terraform show -json plan.bin`. OpenTofu works the same way. |
| `--private-report` | A new file with the addresses of each finding. The report itself has only numbers. |
| `--format` | `json`, `markdown` or `html`. |

All flags for input except `--plan` can be repeated. One old input and one new input, or a
plan, are required.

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
| `planned-destroy` | The plan deletes an object. The rule `still-imported` means that the new output still has the same object, so it exists and is in use. |
| `planned-replace` | The plan deletes an object and creates it again. The argument is the one that forces it. |
| `planned-update` | The plan changes an object. |
| `planned-argument` | The update clears an argument that state has. |
| `planned-entries` | The update removes some entries of a map, such as config vars or tags. |
| `planned-create` | The plan creates an object. If it exists already, import it instead. |
| `planned-forget` | The plan stops managing an object without deleting it. |
| `planned-move` | The plan moves state to another address. |

### Inferred findings

| Code | Meaning |
|---|---|
| `omitted` | The new output does not have an object of the old state. The rule says why, if it is known: `credential` means that current rules leave it out, and other codes come from `--outcome`. |
| `address-missing` | The new configuration lacks the address, and without the new state nobody can tell if the object moved. |
| `removed-integration` | Terraformer no longer imports the type, for example `aws_sagemaker_device_fleet`. |
| `changed-address` | The object has another address. The rule `shared-name` means that several objects share a name and got a suffix. |
| `changed-type` | The object has another type, for example `cloudflare_dns_record` instead of `cloudflare_record`. |
| `changed-folder` | The object moved to another output folder, which has its own state. |
| `address-collision` | The new output has another ID at an address of the old state. |
| `duplicate-owner` | Several resources manage one object, for example [AWS Organizations](aws.md#recover-organization-state) from 0.20.0 and earlier. |
| `repeated-identity` | Several resources have the same type and ID, but nothing proves that they are one object. |
| `wrong-service` | `docdb` or `neptune` of 0.21.0 and earlier wrote a database of another engine. Never destroy it: it is your real database. |
| `argument-removed` | The new configuration lacks an argument that the old one set. The rule `credential` means that imports leave it out now. |
| `argument-added` | The new configuration sets an argument that the old one did not, for example one that a new provider version requires. |
| `entries-removed` | Old state has [Heroku config vars](heroku.md#app-config-vars) that the new configuration does not list. The provider removes them from the live app. |
| `tainted`, `deposed` | Leftovers in old state that Terraform replaces or deletes with the next apply. |

A `moved` or `removed` block in the new configuration settles a change. The report only
counts it under `declared`.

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
can add properties and codes. This stops a job only if a plan deletes or replaces something:

```sh
terraformer-review upgrade-review --old before --new after --plan plan.json > review.json
jq -e '.planned != null and all(.planned.findings[]; .effect != "destroy" and .effect != "replace")' review.json
```

## Incomplete evidence

A file that cannot be understood does not stop the review. The report lists the gap, and the
result is `incomplete`.

| Code | Meaning |
|---|---|
| `not-supplied`, `empty-folder`, `unreadable-folder`, `linked-file` | There is nothing to read, or it cannot be read. Links to files are not followed. |
| `interrupted-publication` | An import stopped while it wrote the folder. Run `terraformer recover` first. |
| `unreadable-state` | State is damaged, encrypted, cut off or not version 4. |
| `state-missing` | Configuration has no state, for example because a bucket has it. |
| `configuration-missing` | State has objects without configuration, so arguments cannot be compared. |
| `unreadable-configuration` | A configuration file is damaged, cut off or has an unusual form. |
| `undecided-configuration` | Variables, functions, conditions, dynamic blocks, `count`, `for_each`, override files or unknown blocks decide what exists. |
| `modules-not-read` | The configuration calls modules. |
| `repeated-address`, `ambiguous-address` | One address has two blocks, or fits several folders. |
| `no-identity`, `ambiguous-identity` | Objects have no ID, or the same one, and nothing shows which is which. |
| `unreadable-manifest`, `missing-file` | The output manifest is damaged or lists a file that is gone. |
| `unreadable-outcome`, `incomplete-import` | The outcome cannot be read, or says that the new import left something out. |
| `unreadable-plan`, `incomplete-plan`, `unknown-plan-action`, `plan-mismatch` | The plan cannot be read, is not finished, has an unknown action, or belongs to another configuration. |

## Limits

* Changed values are not compared. Only a plan shows them.
* The command does not know provider schemas. It cannot tell if a provider clears an argument
  that is missing, except for Heroku config vars, which a test with the real provider covers.
* The Terraformer version is known only from `--outcome`. Otherwise it is reported as unknown.
* Equal IDs in different folders count as one object only if the ARN or every attribute agrees.
* Types of providers that Terraformer does not support are counted without their name.

100,000 resources on each side with a plan need about 300 MiB and four seconds on an Apple M-series
machine.
