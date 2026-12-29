# SPDX-License-Identifier: Apache-2.0
"""Wire formats shared by the AWS service fixtures."""

import json
from urllib.parse import parse_qs

import aws_case


REGION = "us-west-2"
ACCOUNT = "123456789012"
XML = {"Content-Type": "application/xml"}


def api_case(key, resource, service, handle, *, expected, discovery, reads, extra_hosts=(), flags=(), region=REGION):
    # Keep the original fixture's synthetic signing credentials and STS verifier.
    base = aws_case.case(key, region=region)
    env = base["env"]
    del env["SQS_PREFIX"]
    sts = f"sts.{region}.amazonaws.com"
    args = [key, f"--resources={resource}", "--profile=", *flags]
    if service in ("cloudfront", "iam", "route53"):
        # Implicit region keeps STS regional even for a global service.
        env["AWS_REGION"] = region
        hosts = [f"{service}.amazonaws.com"]
        signing_region = "us-east-1"
    else:
        args.append(f"--regions={region}")
        hosts = [f"{service}.{region}.amazonaws.com", *extra_hosts]
        signing_region = region

    def route(method, host, path, query, headers, body):
        if host == sts:
            return base["route"](method, host, path, query, headers, body)
        auth = headers.get("Authorization", "")
        if host not in hosts or not auth.startswith(f"AWS4-HMAC-SHA256 Credential={env['AWS_ACCESS_KEY_ID']}/"):
            return None
        if f"/{signing_region}/{service}/aws4_request" not in auth:
            return None
        return handle(method, host, path, query, body)

    return {
        "args": args, "env": env, "sensitive": base["sensitive"], "hosts": [sts, *hosts],
        "expected": expected, "discovery": discovery, "reads": reads, "route": route,
    }


def query_case(key, resource, service, respond, version=None, **options):
    version = version or {
        "autoscaling": "2011-01-01",
        "ec2": "2016-11-15",
        "elasticache": "2015-02-02",
        "elasticloadbalancing": "2015-12-01",
        "iam": "2010-05-08",
        "rds": "2014-10-31",
        "redshift": "2012-12-01",
        "sns": "2010-03-31",
    }[service]
    namespace = f"http://{service}.amazonaws.com/doc/{version}/"
    if service == "iam":
        namespace = f"https://iam.amazonaws.com/doc/{version}/"

    def handle(method, host, path, query, body):
        if method != "POST" or path != "/" or query:
            return None
        fields = parse_qs(body.decode(), keep_blank_values=True)
        if any(len(values) != 1 for values in fields.values()):
            return None
        if fields.pop("Version", None) != [version] or "Action" not in fields:
            return None
        action = fields.pop("Action")[0]
        result = respond(action, {name: values[0] for name, values in fields.items()})
        if not isinstance(result, str):
            return result
        if service != "ec2":
            result = f"<{action}Result>{result}</{action}Result>"
        return 200, f'<{action}Response xmlns="{namespace}">{result}</{action}Response>', XML

    return api_case(key, resource, service, handle, **options)


def with_stacks(route, region):
    """Answer the scan for stacks: there is one, and it has none of the objects."""
    host = f"cloudformation.{region}.amazonaws.com"
    answers = {
        "ListStacks": f"<StackSummaries><member><StackId>arn:aws:cloudformation:{region}:{ACCOUNT}:stack/fixture/1</StackId>"
                      "<StackStatus>CREATE_COMPLETE</StackStatus></member></StackSummaries>",
        "ListStackResources": "<StackResourceSummaries><member><ResourceType>AWS::S3::Bucket</ResourceType><PhysicalResourceId>fixture-of-the-stack</PhysicalResourceId>"
                              "<ResourceStatus>CREATE_COMPLETE</ResourceStatus></member></StackResourceSummaries>",
    }

    def handle(method, requested, path, query, headers, body):
        if requested != host:
            return route(method, requested, path, query, headers, body)
        action = parse_qs(body.decode()).get("Action", [""])[0]
        if method != "POST" or action not in answers or f"/{region}/cloudformation/aws4_request" not in headers.get("Authorization", ""):
            return None
        return 200, (f'<{action}Response xmlns="http://cloudformation.amazonaws.com/doc/2010-05-15/"><{action}Result>{answers[action]}'
                     f"</{action}Result></{action}Response>"), XML

    return host, handle


def adoptable(result, targets, *, parents=(), moves_only=(), scan=None, state_only=None):
    """Qualify the blocks that adopt proposes for some of the expected objects.

    targets lists the state IDs of each type, or maps them to inventory keys.
    scan is a case whose route answers discovery where an import asks differently.
    state_only names the settings of a type that AWS does not store. The first
    plan after any import records them, and must change nothing else.
    """
    result["adopt"] = {(kind, state): ids[state] if isinstance(ids, dict) else state
                       for kind, ids in targets.items() for state in ids}
    result["adopt_parents"] = list(parents)
    result["adopt_moves_only"] = list(moves_only)
    result["adopt_state_only"] = {kind: set(names) for kind, names in (state_only or {}).items()}
    result["inventory_route"] = (scan or result)["route"]
    region = next((arg.removeprefix("--regions=") for arg in result["args"] if arg.startswith("--regions=")), None)
    if region:
        # Global types never need a scan for stacks, which are regional.
        host, result["inventory_route"] = with_stacks(result["inventory_route"], region)
        result["hosts"] = [*result["hosts"], host]
        result["adopt_flags"] = ["--inspect-managers"]
    return result


def unchanged_after(changes):
    """Return a hook that applies each change to an AWS object and then expects an empty plan.

    A change is the object that the fixture answers with, and what AWS reports later.
    """
    def check_changes(cli, run, root, args):
        state, = (root / "generated").rglob("terraform.tfstate")
        planned = {}
        for what, (item, later) in changes.items():
            before = dict(item)
            item.clear()
            item.update(later)
            try:
                run(state.parent, cli, "plan", "-input=false", "-no-color", "-out=changes.plan")
                shown = json.loads(run(state.parent, cli, "show", "-json", "changes.plan"))
            finally:
                item.clear()
                item.update(before)
                (state.parent / "changes.plan").unlink(missing_ok=True)
            if found := {row["address"]: [row["change"]["actions"], row["change"].get("replace_paths")]
                         for row in shown["resource_changes"] if row["change"]["actions"] != ["no-op"]}:
                planned[what] = found
        if planned:
            raise RuntimeError(f"{cli} plans a change after a normal event: {json.dumps(planned)}")
        print("CHANGES", cli, json.dumps(sorted(changes)), flush=True)

    return check_changes
