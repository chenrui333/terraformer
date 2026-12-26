# SPDX-License-Identifier: Apache-2.0
"""Registry replication to another region and account, without reading any repository."""
from aws_api import ACCOUNT, REGION
from aws_json import json_case


def case(key):
    peer = "210987654321"
    rules = [
        {"destinations": [{"region": "us-east-1", "registryId": ACCOUNT}, {"region": REGION, "registryId": peer}],
         "repositoryFilters": [{"filter": "team/", "filterType": "PREFIX_MATCH"}, {"filter": "base-", "filterType": "PREFIX_MATCH"}]},
        {"destinations": [{"region": "eu-west-1", "registryId": ACCOUNT}]},
    ]

    def respond(action, params):
        if action == "DescribeRegistry" and not params:
            return {"registryId": ACCOUNT, "replicationConfiguration": {"rules": rules}}
        return None

    def identity(kind, attrs):
        # Rule and filter order is part of the configuration.
        observed = [{"destinations": [{"region": d["region"], "registryId": d["registry_id"]} for d in rule["destination"]],
                     **({"repositoryFilters": [{"filter": f["filter"], "filterType": f["filter_type"]} for f in rule["repository_filter"]]}
                        if rule["repository_filter"] else {})}
                    for rule in attrs["replication_configuration"][0]["rule"]]
        if observed != rules or attrs["registry_id"] != ACCOUNT:
            raise RuntimeError("replication lost a rule, destination or repository filter")
        return attrs["id"]

    fixture = json_case(
        key, "ecr", "AmazonEC2ContainerRegistry_V20150921", respond,
        flags=[f"--filter=ecr_replication_configuration={ACCOUNT}"],
        expected={"aws_ecr_replication_configuration": [ACCOUNT]},
        discovery=["DescribeRegistry"], reads=["DescribeRegistry"])
    fixture["identity"] = identity
    fixture["imports"] = {("aws_ecr_replication_configuration", ACCOUNT): ACCOUNT}
    return fixture
