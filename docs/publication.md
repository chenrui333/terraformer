# How an import writes its output

One command can import several regions, projects or accounts. Each one is a
*scope*. Terraformer writes the scopes one after another. This page says what you
can rely on, and how to continue after a failure.

## What is guaranteed

| | Local files | GCS state (`--state=bucket`) | Plan file |
|---|---|---|---|
| After an error, a scope has its old output or its new output | Yes | Yes | Yes |
| The same after a crash, `kill -9` or a power failure | Yes, after `terraformer recover` | Yes, after `terraformer recover`. [One case](#an-upload-without-an-answer) needs a decision from you | Yes. You may have to [remove a lock](#a-locked-plan-file) |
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
  generated/aws/{service}/eu-west-1/: failed, its files are as before
  generated/aws/{service}/eu-west-2/: withheld, its files are as before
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

The next import finds the interruption and prints the complete command. Stop all
other imports first. Run it in the same working directory, with the same
spelling of the paths:

```sh
terraformer recover --bucket my-state generated/aws/vpc generated/aws/subnet
```

It either restores the old output or finishes the cleanup, and says which output
is live. It does not touch files that you changed since. It stops instead and
keeps the journal. You can run it again if it is interrupted, too.

### An upload without an answer

If the process ends during an upload to GCS, nobody knows if the upload still
arrives. `terraformer recover` then stops with `GCS upload outcome unknown` and
prints a `gcloud storage cp` command. That command and the lost upload expect the
same generation of the object, so only one of them can succeed. Run it, then run
`terraformer recover` again. Do this also if `gcloud` reports a failed
precondition: the upload has arrived, and recovery can undo it.

If another program replaced the state, Terraformer does not choose between the
two. Compare the generations, then keep the right one by hand.

### A locked plan file

`terraformer plan` locks `plan.json` with a folder, `plan.json.lock`. The system
does not remove it if the process is killed. If no other export is running, remove
the folder and the `.plan-*` files next to it. They can contain secrets.
