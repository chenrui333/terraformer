# SPDX-License-Identifier: Apache-2.0
"""Run a checksummed terraformer-review binary on its own platform, offline.

Usage: smoke-review.py DIRECTORY TARGET VERSION COMMIT [FULL_CLI ...]

Each FULL_CLI must have the same version and commit. It must then print the
same reports and diagnostics and exit with the same codes.
"""

import copy
import hashlib
import json
import os
from pathlib import Path
import signal
import stat
import subprocess
import sys
import tempfile
import time

# In every fake credential, and never in any output.
CANARY = "ambient-canary"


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


def ambient_credentials(home):
    """Fake AWS, Google and Azure variables and default files."""
    files = {
        ".aws/credentials": f"[default]\naws_access_key_id = {CANARY}\naws_secret_access_key = {CANARY}\n",
        ".aws/config": f"[default]\nregion = {CANARY}\ncredential_process = {CANARY}\n",
        ".azure/azureProfile.json": json.dumps({"subscriptions": [{"id": CANARY, "isDefault": True}]}),
        ".azure/msal_token_cache.json": json.dumps({"AccessToken": {CANARY: {"secret": CANARY}}}),
    }
    google = json.dumps({"type": "authorized_user", "client_id": CANARY, "refresh_token": CANARY})
    for folder in (".config", "AppData/Roaming"):
        files[f"{folder}/gcloud/application_default_credentials.json"] = google
    for name, content in files.items():
        path = home / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)
    names = ("AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_PROFILE", "AWS_REGION",
             "GOOGLE_CLOUD_PROJECT", "GOOGLE_OAUTH_ACCESS_TOKEN",
             "AZURE_CLIENT_ID", "AZURE_CLIENT_SECRET", "AZURE_TENANT_ID",
             "ARM_CLIENT_ID", "ARM_CLIENT_SECRET", "ARM_SUBSCRIPTION_ID", "ARM_TENANT_ID")
    return dict.fromkeys(names, CANARY) | {
        "HOME": str(home), "USERPROFILE": str(home), "XDG_CONFIG_HOME": str(home / ".config"),
        "APPDATA": str(home / "AppData" / "Roaming"),
        "AWS_SHARED_CREDENTIALS_FILE": str(home / ".aws" / "credentials"),
        "AWS_CONFIG_FILE": str(home / ".aws" / "config"),
        "GOOGLE_APPLICATION_CREDENTIALS": str(home / ".config/gcloud/application_default_credentials.json"),
        "AZURE_CONFIG_DIR": str(home / ".azure"),
    }


def check_private_report(binary, manifest, private, env):
    """The identity-bearing file is owner-only, never replaced, and kept only with a verdict."""
    command = [str(binary), "assess", "--manifest", manifest, "--private-report", str(private)]

    def expect(done, want, case):
        if done.returncode != want or bool(done.stderr) != (want == 1):
            sys.exit(f"{binary.name}: {case}: exit {done.returncode}, want {want}\n{done.stderr.decode()}")

    def expect_removed(case):
        if private.exists():
            sys.exit(f"{binary.name}: {case} left the private report")

    options = {"stdin": subprocess.DEVNULL, "stderr": subprocess.PIPE, "env": env}
    failed_gate = [*command, "--fail-on", "incomplete-evidence"]
    done = subprocess.run(failed_gate, stdout=subprocess.PIPE, timeout=30, **options)
    expect(done, 7, "failed gate with a private report")
    kept = private.read_bytes()
    if json.loads(kept)["version"] != 2:
        sys.exit("unexpected private report")
    # Windows has no mode bits: the file inherits the access list of its folder.
    if os.name == "posix" and stat.S_IMODE(private.stat().st_mode) != 0o600:
        sys.exit(f"private report has mode {stat.S_IMODE(private.stat().st_mode):o}")
    done = subprocess.run(command, stdout=subprocess.PIPE, timeout=30, **options)
    expect(done, 1, "existing private report")
    if private.read_bytes() != kept:
        sys.exit("existing private report was changed")
    private.unlink()

    reader, writer = os.pipe()
    os.close(reader)
    done = subprocess.run(command, stdout=writer, timeout=30, **options)
    os.close(writer)
    expect(done, 1, "closed output")
    expect_removed("closed output")

    windows = os.name == "nt"
    # A process group of its own keeps the console event away from this script.
    group = subprocess.CREATE_NEW_PROCESS_GROUP if windows else 0
    # Under nohup, which ignores SIGHUP, a closed terminal must not stop the command.
    cases = [(signal.CTRL_BREAK_EVENT, None)] if windows else [
        (signal.SIGINT, signal.SIG_DFL), (signal.SIGTERM, signal.SIG_DFL),
        (signal.SIGHUP, signal.SIG_DFL), (signal.SIGHUP, signal.SIG_IGN)]
    for number, inherited in cases:
        prepare = None if windows else lambda: signal.signal(number, inherited)
        process = subprocess.Popen(command, stdout=subprocess.PIPE, creationflags=group, preexec_fn=prepare, **options)
        # The verdict does not fit in a pipe, so the command waits for a reader.
        deadline = time.monotonic() + 30
        while not private.exists():
            if process.poll() is not None or time.monotonic() > deadline:
                process.kill()
                sys.exit(f"{binary.name}: no private report to interrupt")
            time.sleep(0.01)
        process.send_signal(number)
        time.sleep(0.5)  # delivery is asynchronous
        verdict, diagnostic = process.communicate(timeout=30)
        done = subprocess.CompletedProcess(command, process.returncode, verdict, diagnostic)
        if inherited == signal.SIG_IGN:
            expect(done, 0, f"ignored {number.name}")
            json.loads(private.read_bytes())
            private.unlink()
        else:
            expect(done, 1, number.name)
            expect_removed(number.name)
        if len(verdict) <= 1 << 16:
            sys.exit("the verdict fits in a pipe; use more resources")


def main():
    directory, target, version, commit, *full = sys.argv[1:]
    binary = verified_binary(Path(directory), target)
    binaries = [binary, *(Path(path).resolve() for path in full)]
    if os.name == "posix":
        os.umask(0)  # only the command's own mode can protect its files

    with tempfile.TemporaryDirectory(prefix="review é ") as folder:
        # Absolute native paths: a drive and backslashes on Windows.
        root = Path(folder).resolve()
        ambient = os.environ | ambient_credentials(root / "home")

        def write(name, value):
            # Local editors on Windows save CRLF; it must not change a review.
            path = root / name
            path.write_bytes(json.dumps(value, indent=1).replace("\n", "\r\n").encode())
            return str(path)

        def execute(exe, want, *args, env=ambient):
            done = subprocess.run([str(exe), *args], capture_output=True, stdin=subprocess.DEVNULL, timeout=30, env=env)
            if done.returncode != want:
                sys.exit(f"{exe.name} {args}: exit {done.returncode}, want {want}\n{done.stderr.decode()}")
            if b"\r" in done.stdout:
                sys.exit(f"{args}: carriage return in the report")
            # A diagnostic replaces the report; findings alone do not add one.
            if bool(done.stdout) == bool(done.stderr):
                sys.exit(f"{args}: expected either a report or a diagnostic")
            if CANARY.encode() in done.stdout + done.stderr:
                sys.exit(f"{args}: printed an ambient credential")
            return done.stdout.decode(), done.stderr.decode()

        def run(want, *args):
            result = execute(binary, want, *args)
            for exe in binaries[1:]:
                if execute(exe, want, *args) != result:
                    sys.exit(f"{args}: {exe.name} prints something else")
            return result[0]

        if run(0, "version") != f"Terraformer {version}\n":
            sys.exit("wrong version")
        if run(0, "version", "--commit") != f"{commit}\n":
            sys.exit("wrong source commit")

        def vpc(number):
            return {"id": f"vpc-{number:08x}", "ownership": "account", "evidence": ["caller-account"],
                    "config": {"cidr": "10.0.0.0/16", "tenancy": "default", "secondary_cidrs": "(not set)"}}

        inventory = {"version": 1, "provider": "aws", "account": "111111111111", "region": "us-east-1",
                     "collections": [{"type": "aws_vpc", "status": "complete", "resources": [vpc(1)]}]}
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
        clean = {name: value for name, value in os.environ.items()
                 if not name.startswith(("AWS_", "AZURE_", "ARM_", "GOOGLE_"))}
        if execute(binary, 0, "compare", before, after, "--json", env=clean)[0] != plain:
            sys.exit("ambient credentials changed the report")
        run(3, "migration-review", "--source", before, "--destination", before, detailed)
        run(4, "compare", before, before, "--mapping", reversed_mapping, detailed)
        adopt = ("adopt", "--inventory", before, "--format", "json", detailed)
        bind = ("--bind", "1:aws:111111111111:us-east-1")
        run(2, *adopt, "--state", empty, *bind)
        run(5, *adopt, "--state", legacy)
        # Two spellings of one file must not count as two workspaces.
        alias = os.path.join(root, ".", "empty.tfstate").replace("\\", "/")
        if os.name == "nt":
            alias = alias.upper()
        run(6, *adopt, "--state", empty, "--state", alias)
        run(1, "compare", before, str(root / "missing.json"), detailed)

        # One absolute path and one relative to the manifest, both native.
        many = copy.deepcopy(inventory)
        many["collections"][0]["resources"] = [vpc(number) for number in range(1000)]
        (root / "nested").mkdir()
        write("nested/source.json", many)
        many["account"] = "222222222222"
        manifest = write("manifest.json", {
            "version": 1, "source": {"inventory": os.path.join("nested", "source.json")},
            "destination": {"inventory": write("destination.json", many)}})
        assess = ("assess", "--manifest", manifest, "--as-of", "2027-01-31T09:00:00Z")
        verdict = json.loads(run(0, *assess))
        gated = json.loads(run(7, *assess, "--fail-on", "incomplete-evidence"))
        if verdict["readiness"] != "incomplete" or [gate["result"] for gate in gated["gates"]] != ["fail"]:
            sys.exit("unexpected assessment verdict")
        run(1, *assess, "--fail-on", "stale-evidence")
        for exe in binaries:
            check_private_report(exe, manifest, root / "private é.json", ambient)

        for absent in ("import", "plan", "inventory", "recover"):
            execute(binary, 1, absent)
    compared = f", same as {', '.join(exe.name for exe in binaries[1:])}" if full else ""
    print(f"Verified {binary.name}: Terraformer {version}, exits 0 to 7, private report{compared}")


if __name__ == "__main__":
    main()
