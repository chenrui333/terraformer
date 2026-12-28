# How an import writes its output

One command can import several regions, projects or accounts. Each one is a
*scope*. Terraformer writes the scopes one after another. This page says what you
can rely on, and how to continue after a failure.

## What is guaranteed

| | Local files | GCS state (`--state=bucket`) | Plan file |
|---|---|---|---|
| After an error, a scope has its old output or its new output | Yes | Yes | Yes |
| The same after a crash, `kill -9` or a power failure | Yes, after `terraformer recover` | Yes, after `terraformer recover`. [One case](#a-first-upload-without-an-answer) can stay open | Yes. You may have to [remove a lock](#a-locked-plan-file) |
| All scopes of a command change together | No | No | No |
| Other programs never see a half-written scope | No | No | Yes |
| Two Terraformer commands cannot write a scope at the same time | Yes | Yes | Yes |
| An import does not replace what another command wrote after it started. `terraformer import plan` does not check this | Yes | Yes | Yes |
| `terraform apply` cannot run at the same time | No | No | – |

The guarantees need a file system that keeps its promises about locks, renames,
hard links and `fsync`. Local disks do. Some network file systems do not.

Terraformer keeps the journal of a scope inside its output folder. A `TMPDIR` on
another disk is therefore safe.

## Checks before discovery

Before it reads a region or project, a command checks its output folders. It
exits 1 if a folder:

- has an unfinished import, or another import writes to it
- does not let you create files
- is on a file system without hard links, such as exFAT

It also stops if the `--report` file already exists.

With `--strict`, more [checks](import-outcome.md#exit-codes) follow before the
first scope is written. For bucket state, they compare the state objects with
your last import. They also estimate the disk space, from the size of the import
and a copy of the old files. If that is more than the free space, you see a
warning with both numbers. It is only an estimate, so the command continues. Linux
and macOS only.

These checks cannot promise that the write succeeds. A disk can fill up later, and
only a write shows if you may write to a bucket.

## If a command fails

The error ends with the status of each scope:

```text
status of the output:
  generated/aws/{service}/us-east-1/: published
  generated/aws/{service}/eu-west-1/: failed, not changed by this command
  generated/aws/{service}/eu-west-2/: withheld, not changed by this command
```

`output.status` in the [summary](import-outcome.md#read-the-summary) has the same
values:

| Status | Meaning | What to do |
|---|---|---|
| `published` | The new output is complete. | Nothing |
| `withheld` | Terraformer did not try to write it. | Fix the other scope |
| `failed` | Discovery, a check or the write failed. | Fix the error |
| `needs-recovery` | This or an earlier import was interrupted. If `published` is `true`, the new output is complete, and only the cleanup is missing. | Run `terraformer recover` |

Then run the same command again, with a new `--report` file. It repeats the
discovery. Output that is still the same is checked and not written again.

If you edited or applied a published output in the meantime, Terraformer does not
replace it. Use a new output folder, or select only the other regions or projects.

## Recover an interrupted import

The next import finds the interruption and prints the complete command, for
PowerShell on Windows and for `sh`, `bash` or `zsh` elsewhere. If a folder has
characters that a shell may change, it lists the folders instead. Stop all other
imports first. Run the command in the same working directory, with the same
spelling of the paths:

```sh
terraformer recover --bucket my-state generated/aws/vpc generated/aws/subnet
```

It either restores the old output or finishes the cleanup, and says which output
is live. It does not touch files that you changed since. It stops instead and
keeps the journal. You can run it again if it is interrupted, too.

For bucket state, recovery also restores the old state object. It does so only if
no other program changed the object since. If one did, it stops. Compare the
versions of the object and keep the right one by hand.

### A first upload without an answer

If the process ends during an upload to GCS, nobody knows if the upload still
arrives. If the bucket already had a state, recovery writes the old state back,
which also makes the lost upload invalid.

The first upload of a state has nothing to write back. Deleting an object does not
stop a lost upload that creates it. So `terraformer recover` stops with
`GCS upload outcome unknown`, names the object and keeps the journal:

- The process may have ended before it sent anything. Then the object never appears.
- If the object appears later, run `terraformer recover` again. It checks that the
  object is from this import, and deletes it.
- To import now, use another output folder. Its state is another object.

One rare case remains. Terraformer repeats an upload if GCS does not answer. If it
then undoes a first upload, an earlier request can still create the object. The
next import refuses to overwrite it.

### A locked plan file

`terraformer plan` locks `plan.json` with an empty folder, `plan.json.lock`. The
system does not remove it if the process is killed. If you are sure that no other
export is running, remove this folder.

A killed export can also leave a private copy of the plan next to it, with a name
such as `.plan-123456`. It can contain secrets. Check that a file is such a copy
before you delete it.
