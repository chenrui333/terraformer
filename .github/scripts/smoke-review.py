# SPDX-License-Identifier: Apache-2.0
"""Run a checksummed terraformer-review binary on its own platform, offline.

Usage: smoke-review.py DIRECTORY TARGET VERSION COMMIT
"""

import copy
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def verified_binary(directory, target):
    name = f"terraformer-review-{target}" + (".exe" if target.startswith("windows-") else "")
    rows = [row.split() for row in (directory / "SHA256SUMS").read_text().splitlines()]
    if [row[1:] for row in rows] != [[name]]:
        sys.exit(f"expected one checksum, for {name}")
    binary = directory / name
    if hashlib.sha256(binary.read_bytes()).hexdigest() != rows[0][0]:
        sys.exit(f"checksum mismatch: {name}")
    binary.chmod(0o755)
    return binary.resolve()


def main():
    directory, target, version, commit = sys.argv[1:]
    binary = verified_binary(Path(directory), target)

    with tempfile.TemporaryDirectory(prefix="review é ") as folder:
        # Absolute native paths: a drive and backslashes on Windows.
        root = Path(folder).resolve()

        def write(name, value):
            # Local editors on Windows save CRLF; it must not change a review.
            path = root / name
            path.write_bytes(json.dumps(value, indent=1).replace("\n", "\r\n").encode())
            return str(path)

        def run(want, *args):
            done = subprocess.run([str(binary), *args], capture_output=True, stdin=subprocess.DEVNULL, timeout=30)
            if done.returncode != want:
                sys.exit(f"{args}: exit {done.returncode}, want {want}\n{done.stderr.decode()}")
            if b"\r" in done.stdout:
                sys.exit(f"{args}: carriage return in the report")
            # A diagnostic replaces the report; findings alone do not add one.
            if bool(done.stdout) == bool(done.stderr):
                sys.exit(f"{args}: expected either a report or a diagnostic")
            return done.stdout.decode()

        if run(0, "version") != f"Terraformer {version}\n":
            sys.exit("wrong version")
        if run(0, "version", "--commit") != f"{commit}\n":
            sys.exit("wrong source commit")

        vpc = {"id": "vpc-12345678", "ownership": "account", "evidence": ["caller-account"],
               "config": {"cidr": "10.0.0.0/16", "tenancy": "default", "secondary_cidrs": "(not set)"}}
        inventory = {"version": 1, "provider": "aws", "account": "111111111111", "region": "us-east-1",
                     "collections": [{"type": "aws_vpc", "status": "complete", "resources": [vpc]}]}
        before = write("before.json", inventory)
        changed = copy.deepcopy(inventory)
        changed["collections"][0]["resources"][0]["config"]["tenancy"] = "dedicated"
        after = write("after.json", changed)
        reversed_mapping = write("mapping.json", {
            "left": {"account": "222222222222", "region": "us-east-1"},
            "right": {"account": "111111111111", "region": "us-east-1"}, "pairs": []})
        empty = write("empty.tfstate", {"version": 4, "resources": []})
        legacy = write("legacy.tfstate", {"version": 3, "modules": []})
        detailed = "--detailed-exitcode"

        report = run(0, "compare", before, before, "--json", detailed)
        if json.loads(report)["compared"] != 1:
            sys.exit("unchanged inventories were not compared")
        plain = run(0, "compare", before, after, "--json")
        if run(2, "compare", before, after, "--json", detailed) != plain:
            sys.exit("detailed exit changed the report")
        run(3, "migration-review", "--source", before, "--destination", before, detailed)
        run(4, "compare", before, before, "--mapping", reversed_mapping, detailed)
        adopt = ("adopt", "--inventory", before, "--format", "json", detailed)
        bind = ("--bind", "1:aws:111111111111:us-east-1")
        run(2, *adopt, "--state", empty, *bind)
        run(5, *adopt, "--state", legacy)
        # Two spellings of one file must not count as two workspaces.
        alias = os.path.join(root, ".", "empty.tfstate").replace("\\", "/")
        run(6, *adopt, "--state", empty, "--state", alias)
        run(1, "compare", before, str(root / "missing.json"), detailed)
        for absent in ("import", "plan", "inventory", "recover"):
            run(1, absent)
    print(f"Verified {binary.name}: Terraformer {version}, exits 0 to 6")


if __name__ == "__main__":
    main()
