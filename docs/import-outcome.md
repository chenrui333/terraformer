# Check what an import left out

An import can succeed and still leave something out. Terraformer skips objects
that hold a secret, and objects that belong to someone else. Two options show
this to scripts:

- `--report FILE --report-format outcome` writes a summary without names or IDs.
- `--strict` publishes nothing if the import is incomplete. `--strict-accept`
  names reasons that you accept.

Both work with `terraformer import PROVIDER` and `terraformer plan PROVIDER`. The
summary also works with `terraformer import plan`. Without these options, output,
exit codes and files stay the same.

```sh
terraformer import aws --resources=vpc,sns --regions=us-east-1 \
  --strict --report=outcome.json --report-format=outcome
```

## Exit codes

| Code | Meaning |
|---|---|
| 0 | The import finished. With `--strict`, every scope is complete and was published. |
| 1 | The command failed, was interrupted, or could not write the output or the report. |
| 8 | `--strict` refused an incomplete import. Nothing was published. The reasons are on stderr and in the report. |

Codes 2 to 7 belong to the [review commands](getting-started.md#automation).

Both options need at least one service. If `--excludes` removes all of them, the
command exits 1.

`--report` writes its file for every failure, also if the command stops before
the import starts, for example because it cannot connect to the target. Only an
unknown or invalid option leaves no report.

A strict command first discovers and checks every region and project, and then
publishes. If one of them is incomplete, existing files stay as they were.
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
the discovery. Use `--strict` with `terraformer plan`.

## Read the summary

The file follows the [JSON schema](schemas/import-outcome-v1.schema.json). Each
entry in `scopes` is one region, project or account, in the order of the command.

| Field | Meaning |
|---|---|
| `not_found` | IDs in `--filter` options that no region, project or service has. |
| `unmatched_filters` | Other filters that matched nothing. This is not a failure. |
| `accepted` | The codes that you passed to `--strict-accept`. |
| `requested` | IDs that your `--filter` options name. 0 means that no filter names an ID. A service counts only the filters for its own name and the types that it found. |
| `observed` | Objects that discovery found for the request, including the ones that it skipped. |
| `imported` | Objects in the written output. |
| `skipped` | Objects that Terraformer left out on purpose. |
| `failed` | Objects that Terraformer could not read or convert. |
| `unread_lists` | Lists that Terraformer could not read. Nobody knows what they contain. |
| `complete` | Discovery finished, and every reason is expected. |
| `published` | The output was written. |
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
but nothing was written), `failed` or `not-started`.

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
service with `--excludes`, or select the other objects by ID with `--filter`.
Manage the object by hand.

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
cases Terraformer knows what it left out. The scope still has `complete: false`,
and the accepted reasons have `accepted`. The option never accepts a failure, a
denied request, an object that you select by ID, a service that did not start, or
a list that Terraformer did not read. One kind of list is an exception: with `operator-input` you accept lists
that need a filter from you.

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
state elsewhere, compare its addresses with the new import yourself, and read the
plan. A changed address without a move shows as destroy and create. It also
cannot compare types whose state has no `id`, and it does not know which names
of an output from v0.21.0 or older were shared.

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
