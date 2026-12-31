# Check what an import left out

An import can succeed and still leave something out. Terraformer skips objects
that hold a secret, and objects that belong to someone else. Two options show
this to scripts:

- `--report FILE --report-format outcome` writes a summary without names or IDs.
- `--strict` publishes nothing if the import is incomplete. `--strict-accept`
  names known skips that you accept. The import is then published, but stays
  incomplete.

Both work with `terraformer import PROVIDER` and `terraformer plan PROVIDER`. The
summary also works with `terraformer import plan`. Without these options, output,
exit codes and files stay the same.

```sh
terraformer import aws --resources=vpc,sns --regions=us-east-1 \
  --strict --report=outcome.json --report-format=outcome
```

## Complete, accepted and published

These are three separate answers:

- **Complete**: discovery finished, nothing failed, and Terraformer left out only
  what it should leave out by design (an [expected reason](#reason-codes)).
  `--strict-accept` never changes this answer.
- **Accepted**: with `--strict`, every reason is expected or accepted, and you
  accepted at least one with `--strict-accept`. This is your policy, not a
  property of the import.
- **Published**: the output was written. It is *partly* published if some
  regions, projects or accounts were written and others were not. `published` at
  the top of the summary is then `false`, and `output.published` of each entry in
  `scopes` says which ones were written.

What can be missing from an import:

- An **expected exclusion** has an expected reason. The import stays complete.
- A **known skip** is an object that Terraformer saw and left out, or a list that
  it did not request because it needs a filter or option from you. You can accept
  four codes.
- An **unread list** was denied, failed or came back in part. Nobody knows what
  it contains, so you cannot accept it.
- A **missing ID** is in your `--filter`, but nothing has it. You cannot accept
  it.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | The import finished and was published. Without `--strict`, or with `--strict-accept`, it can be incomplete. |
| 1 | The command failed, was interrupted, or could not check or write the output or the report. Regions or projects that it already wrote stay. |
| 8 | `--strict` refused the import, because it lacks something that is neither expected nor accepted. Nothing was published. The reasons are on stderr and in the report. |

With `--strict`, a service or object that cannot be read leads to 8, because
the command still finishes its check. An error that ends the command leads to 1,
also if another region would lead to 8. One exception: if a GitHub rate limit
lasts longer than `--rate-limit-wait`, discovery ends early, and the exit code is
still 8.

Codes 2 to 7 belong to the [review commands](getting-started.md#automation).

This table shows a command for several regions. The problem is in the last one,
and the others are complete. Projects, accounts and services work in the same way.
"–" means that there is nothing to accept, or no `--strict`.

| Situation | Options | Complete | Accepted | Published | Exit code |
|---|---|---|---|---|---|
| Nothing is left out | none | true | – | yes | 0 |
| Nothing is left out | `--strict` | true | – | yes | 0 |
| Only expected exclusions, such as an object that the platform manages | none | true | – | yes | 0 |
| Only expected exclusions, such as an object that the platform manages | `--strict` | true | – | yes | 0 |
| A known skip, such as an object with a secret | none | false | – | yes | 0 |
| A known skip, such as an object with a secret | `--strict` | false | no | no | 8 |
| A known skip, such as an object with a secret | `--strict-accept` | false | yes | yes | 0 |
| Two known skips, but you accept only one code | `--strict-accept` | false | no | no | 8 |
| A list that needs a filter or option from you | none | false | – | yes | 0 |
| A list that needs a filter or option from you | `--strict` | false | no | no | 8 |
| A list that needs a filter or option from you | `--strict-accept` | false | yes | yes | 0 |
| An unread list, such as an optional service that denies access | none | false | – | yes | 0 |
| An unread list, such as an optional service that denies access | `--strict-accept` | false | no | no | 8 |
| A service or object that failed | none | false | – | partly | 1 |
| A service or object that failed | `--strict-accept` | false | no | no | 8 |
| An ID in a filter that nothing has | none | false | – | yes | 0 |
| An ID in a filter that nothing has | `--strict-accept` | false | no | no | 8 |
| A skipped object that a filter names by ID | none | false | – | yes | 0 |
| A skipped object that a filter names by ID | `--strict-accept` | false | no | no | 8 |
| An interruption during discovery | none | false | – | partly | 1 |
| An interruption during discovery | `--strict` | false | no | no | 1 |
| A failed check before writing, such as an output folder with a foreign state file | none | false | – | partly | 1 |
| A failed check before writing, such as an output folder with a foreign state file | `--strict` | false | no | no | 1 |
| A failure while writing the last region | none | false | – | partly | 1 |
| A failure while writing the last region | `--strict` | false | no | partly | 1 |
| An interruption after the first region was written | `--strict` | false | no | partly | 1 |

`--strict-accept` in the table includes `--strict`, which it needs. Many services
fail instead of skipping an object that a filter names by ID. Without `--strict`,
the command then exits 1.

If the command cannot write the report, it exits 1, even if it published the
output or refused it. There is no summary then.

Both options need at least one service. If `--excludes` removes all of them, the
command exits 1.

`--report` writes its file for every failure, also if the command stops before
the import starts, for example because it cannot connect to the target. Only an
unknown or invalid option leaves no report.

A strict command first discovers and checks every region and project, and then
publishes. If it refuses one of them, existing files stay as they were.
Without `--strict`, a command publishes each region or project as soon as it is
ready.

Until it publishes, a strict command holds the results in one private temporary
file. The file can contain secrets. Only your user can open it, and the system
removes it when the command ends, also after a crash. It is about as large
as the state files together. Set `TMPDIR` (`TMP` on Windows) to use another disk.

Before it writes the first region or project, a strict command also checks the
identity of the session and every output folder. It exits 1 and writes nothing if
a folder:

- belongs to another import scope
- would be written by two regions or projects of this command
- would get fewer resources than it has
- has an unfinished publication, or a state file that Terraformer did not write
- has output files that someone edited, applied or deleted since the last import

Some errors can only appear while it writes, for example a full disk, a refused
upload to a bucket, a file of yours with the name of a new output file, or a
[changed address](#objects-with-the-same-name). The
command then exits 1, and regions or projects that it already wrote stay. The
error lists the status of each one. See
[how an import writes its output](publication.md) for what to do next.

`terraformer import plan` does not accept `--strict`, because it does not repeat
the discovery. Use `--strict` with `terraformer plan`. A replay always
[checks its output](publication.md#replay-a-saved-plan) before it writes.

## Read the summary

The file follows the [JSON schema](schemas/import-outcome-v1.schema.json). Each
entry in `scopes` is one region, project or account, in the order of the command.

| Field | Meaning |
|---|---|
| `not_found` | IDs in `--filter` options that no region, project or service has. |
| `unmatched_filters` | Other filters that matched nothing. This is not a failure. |
| `accepted` at the top | The codes that you passed to `--strict-accept`. It does not say that they were enough. |
| `accepted` in a reason | You accepted this reason. The import stays incomplete. |
| `requested` | IDs that your `--filter` options name. 0 means that no filter names an ID. A service counts only the filters for its own name and the types that it found. |
| `observed` | Objects that discovery found for the request, including the ones that it skipped. |
| `imported` | Objects in the written output. |
| `skipped` | Objects that Terraformer left out on purpose. |
| `failed` | Objects that Terraformer could not read or convert. |
| `unread_lists` | Lists that Terraformer could not read, or did not request because they need a filter or option from you. |
| `complete` | Discovery finished, and every reason is expected. Accepted reasons do not count as expected. A failure to write the output is a reason, too. |
| `published` | The output was written. At the top, it means every region, project and account. |
| `output.status` | `published`, `withheld`, `failed` or `needs-recovery`. See [the table](publication.md#if-a-command-fails). |
| `action` | What you have to do. |

`observed` can be larger than the other counts together. Filters on attributes,
duplicates and an output that was not published also leave objects out.

`notes` appears on a service if an imported object lacks arguments. The code
`rejected-values` counts values that the provider returns but does not accept in
a configuration, for example a zero for a setting that is off. The search for
them has a limit, and values that it did not reach are left out and counted, too.
The log on stderr names each argument and says which ones were not tested. Notes do not make an import incomplete, but check the first
plan of these objects.

`status` says how far a service got: `published`, `withheld` (discovery finished,
but nothing was written), `failed` or `not-started`. After an interrupt, the
service that was running is `failed` with the only reason `cancelled`, and the
services after it are `not-started`.

`output.location` is a path pattern. `{output}` is your `--path-output`.
`{folder}` replaces a region, a project or a folder that you named.

## Reason codes

Expected reasons do not make an import incomplete:

| Code | Meaning |
|---|---|
| `deleted` | The object is deleted, being deleted or retired. |
| `duplicate` | Another resource in the output already contains the object. |
| `ownership` | Another account, project or tool owns the object. |
| `provider-managed` | The platform creates and manages the object. |
| `unavailable` | The account, region or plan does not offer the service. |

All other reasons do:

| Code | Meaning |
|---|---|
| `authentication` | The credentials are missing, invalid or expired. |
| `cancelled` | The command was interrupted. |
| `conversion` | Terraformer could not turn state into configuration. |
| `credential` | The output would contain a secret, or lose one in an update. |
| `incomplete-discovery` | A list failed or did not return everything. |
| `internal` | Terraformer or a provider plugin crashed. |
| `not-found` | An ID filter matches nothing in any region, project or selected service, or another filter excludes the ID. |
| `not-ready` | The object is changing or failed. |
| `operator-input` | A filter or option is missing or wrong, or you must decide if an object is yours. Select it by ID to import it. |
| `permission` | Access was denied. Some services give the same answer for a feature that you do not have. |
| `provider-error` | The provider plugin could not read the object. |
| `publication` | The output could not be checked or written. |
| `rate-limit` | The service throttled the requests. |
| `unexplained` | Terraformer read the object, then dropped it without a reason. This is a bug. |
| `unsupported` | Terraformer cannot represent the object or does not know the service. |

To pass `--strict` with an object that Terraformer cannot import, exclude its
service with `--excludes`, select the other objects by ID with `--filter`, or
[accept the skip](#accept-known-skips). Manage the object by hand.

A failed service always makes an import incomplete, whatever its reason. So does
an object that you select by ID and that Terraformer leaves out. Its reason has
`requested`.

## Filters that match nothing

An ID filter names an object that you expect. If no region, project or selected
service has it, the import is incomplete, and the reason is `not-found`. This
covers `--filter=vpc=vpc-123` and `--filter="Name=id;Value=vpc-123"`. An import
that failed or stopped early does not claim that an ID is missing. With several
ID filters for one type, only the IDs that all of them name count. Name each object
once: a second form of its ID, such as a full name next to a short one, can count
as missing.

The object itself must be found. Objects that refer to it are not enough. With
`--resources=subnet --filter=vpc=vpc-123`, the VPC counts as missing, and the
filter does not limit the subnets. To select them, use one of their own fields:
`--filter="Type=subnet;Name=vpc_id;Value=vpc-123"`.

The summary counts missing IDs, but does not show them. With `--strict` and
`--report-format events`, the private report names them.

Filters on other fields may match nothing. `unmatched_filters` counts them.

## Accept known skips

`--strict-accept` lets a strict import continue with skips that you know:

```sh
terraformer import aws --resources=s3control --regions=us-east-1 \
  --strict --strict-accept=operator-input,credential
```

It takes `credential`, `not-ready`, `operator-input` and `unsupported`. In these
cases Terraformer knows what it left out. The import is published and exits 0,
but the scope still has `complete: false`, and the accepted reasons have
`accepted: true`.

The option never accepts a failure, a denied request, an internal error, an
unread list, an object that you select by ID, or a service that did not start. It
refuses them even if they have one of the four codes, and even if the same
service also has skips that you accept.

With `operator-input` you also accept lists that Terraformer did not request,
because they need a filter or option from you. They count in `unread_lists`.

For example, S3 does not say if four equal public access settings of an account
come from the account or from an Organizations policy. Terraformer skips them
with `operator-input`. Check both, then accept the code.

## Objects with the same name

If several objects of a type in the output have the same name, Terraformer adds a
part of the ID or location, or 16 characters that depend only on the ID, to each
of their addresses, for example `tfer--web-6b86b273ff34fce1`. The log shows each
old and new address. The output manifest lists them under `shared_names`.

An address can therefore change when a second object gets the same name, or when
it disappears. If the output folder already holds an import with the old address,
Terraformer refuses to change it and writes nothing. Import into an empty folder,
then keep the old state in one of these ways:

- Add a `moved` block for each changed address to the new configuration.
- Run `terraform state mv OLD_ADDRESS NEW_ADDRESS`.

Terraformer sees only the state in its output folder or bucket. If you copied a
state elsewhere, compare it with the new import by using
[`upgrade-review`](upgrade-review.md), and read the plan. A changed address without a move shows as destroy and create.
`upgrade-review` cannot compare most types whose state has no `id`. Kubernetes
manifests are an exception. It also does not know which names of an output from
v0.21.0 or older were shared.

## Limits

The summary lists its own limits:

- Terraformer checks only the services, regions and filters that you request.
- It counts reported omissions, and objects that Terraformer read and then
  dropped. Discovery can still leave objects out without reporting them.
  `complete` is not proof that nothing is missing.
- Only ID filters must match something. `unmatched_filters` counts the others.
- `terraformer import plan` does not know what discovery left out of the plan.
- A command that stops at an error does not reach later regions and projects.

## Keep names private

The outcome has no resource names, IDs, values, project names or error text. It
does show service names, resource types, your Terraformer version, and AWS and
Google Cloud regions that the provider accepted. Services of a Kubernetes import
can be named after your custom resources.

The default format, `--report-format events`, lists every imported resource by its
Terraform address and contains error messages. Keep it private. Only its owner
can read the file on Linux and macOS. The messages on stderr also name objects.
